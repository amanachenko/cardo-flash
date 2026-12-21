// Package forecast holds the small learning core the predictions use: gradient-boosted regression
// trees (the XGBoost recipe — second-order gradients, L2 leaf regularisation, shrinkage, depth
// limit, minimum leaf weight) in plain Go, so the single binary needs no Python or C library.
// The data it sees are the counts cardo-flash already stores; it never reads content.
package forecast

import (
	"math"
	"sort"
)

// Loss selects the objective.
type Loss int

const (
	Squared  Loss = iota // regression (predict a number, e.g. log cost)
	Logistic             // binary classification (predict a probability)
)

// Params are the boosting hyper-parameters.
type Params struct {
	Rounds    int     // trees
	Depth     int     // max depth per tree
	Eta       float64 // shrinkage
	Lambda    float64 // L2 on leaf weights
	MinChild  float64 // min hessian sum per leaf
	Subsample float64 // row fraction per tree (1 = all), deterministic stride sampling
	Loss      Loss
}

// DefaultParams are conservative settings for small data.
func DefaultParams(l Loss) Params {
	return Params{Rounds: 150, Depth: 3, Eta: 0.08, Lambda: 1, MinChild: 5, Subsample: 0.8, Loss: l}
}

type node struct {
	feature     int
	threshold   float64
	left, right *node
	leaf        bool
	value       float64
}

func (n *node) predict(x []float64) float64 {
	for !n.leaf {
		if x[n.feature] <= n.threshold {
			n = n.left
		} else {
			n = n.right
		}
	}
	return n.value
}

// Model is a trained ensemble.
type Model struct {
	base  float64
	trees []*node
	eta   float64
	loss  Loss
	gain  []float64 // total split gain per feature: importance
}

// Train fits the ensemble on rows X (n × d) and targets y.
func Train(X [][]float64, y []float64, p Params) *Model {
	n := len(X)
	if n == 0 {
		return &Model{loss: p.Loss}
	}
	d := len(X[0])
	m := &Model{eta: p.Eta, loss: p.Loss, gain: make([]float64, d)}
	mean := 0.0
	for _, v := range y {
		mean += v
	}
	mean /= float64(n)
	if p.Loss == Logistic {
		mean = math.Min(math.Max(mean, 1e-4), 1-1e-4)
		m.base = math.Log(mean / (1 - mean))
	} else {
		m.base = mean
	}
	// Pre-sort row indices per feature once.
	order := make([][]int, d)
	for f := 0; f < d; f++ {
		idx := make([]int, n)
		for i := range idx {
			idx[i] = i
		}
		sort.SliceStable(idx, func(a, b int) bool { return X[idx[a]][f] < X[idx[b]][f] })
		order[f] = idx
	}
	pred := make([]float64, n)
	for i := range pred {
		pred[i] = m.base
	}
	g, h := make([]float64, n), make([]float64, n)
	for r := 0; r < p.Rounds; r++ {
		for i := range pred {
			switch p.Loss {
			case Logistic:
				pr := 1 / (1 + math.Exp(-pred[i]))
				g[i], h[i] = pr-y[i], math.Max(pr*(1-pr), 1e-6)
			default:
				g[i], h[i] = pred[i]-y[i], 1
			}
		}
		in := make([]bool, n)
		for i := range in {
			// Deterministic subsample: a stride pattern that shifts every round.
			in[i] = p.Subsample >= 1 || float64((i*7919+r*104729)%1000)/1000 < p.Subsample
		}
		t := m.grow(X, g, h, in, order, 0, p)
		m.trees = append(m.trees, t)
		for i := range pred {
			pred[i] += p.Eta * t.predict(X[i])
		}
	}
	return m
}

func (m *Model) grow(X [][]float64, g, h []float64, in []bool, order [][]int, depth int, p Params) *node {
	var G, H float64
	for i, ok := range in {
		if ok {
			G += g[i]
			H += h[i]
		}
	}
	leaf := &node{leaf: true, value: -G / (H + p.Lambda)}
	if depth >= p.Depth || H < 2*p.MinChild {
		return leaf
	}
	score := func(gs, hs float64) float64 { return gs * gs / (hs + p.Lambda) }
	parent := score(G, H)
	best, bf, bt := 0.0, -1, 0.0
	for f, idx := range order {
		var gl, hl float64
		for k := 0; k < len(idx)-1; k++ {
			i := idx[k]
			if !in[i] {
				continue
			}
			gl += g[i]
			hl += h[i]
			// next in-node row
			nx := k + 1
			for nx < len(idx) && !in[idx[nx]] {
				nx++
			}
			if nx >= len(idx) || X[idx[nx]][f] == X[i][f] {
				continue
			}
			if hl < p.MinChild || H-hl < p.MinChild {
				continue
			}
			gain := score(gl, hl) + score(G-gl, H-hl) - parent
			if gain > best {
				best, bf, bt = gain, f, (X[i][f]+X[idx[nx]][f])/2
			}
		}
	}
	if bf < 0 || best <= 1e-9 {
		return leaf
	}
	m.gain[bf] += best
	li, ri := make([]bool, len(in)), make([]bool, len(in))
	for i, ok := range in {
		if !ok {
			continue
		}
		if X[i][bf] <= bt {
			li[i] = true
		} else {
			ri[i] = true
		}
	}
	return &node{feature: bf, threshold: bt,
		left: m.grow(X, g, h, li, order, depth+1, p), right: m.grow(X, g, h, ri, order, depth+1, p)}
}

// Predict returns the model output: a value for Squared, a probability for Logistic.
func (m *Model) Predict(x []float64) float64 {
	v := m.base
	for _, t := range m.trees {
		v += m.eta * t.predict(x)
	}
	if m.loss == Logistic {
		return 1 / (1 + math.Exp(-v))
	}
	return v
}

// Importance is each feature's share of the total split gain.
func (m *Model) Importance() []float64 {
	out := make([]float64, len(m.gain))
	total := 0.0
	for _, v := range m.gain {
		total += v
	}
	for i, v := range m.gain {
		if total > 0 {
			out[i] = v / total
		}
	}
	return out
}

// AUC is the area under the ROC curve of scores against 0/1 labels.
func AUC(scores, labels []float64) float64 {
	type pair struct{ s, l float64 }
	ps := make([]pair, len(scores))
	for i := range scores {
		ps[i] = pair{scores[i], labels[i]}
	}
	sort.Slice(ps, func(a, b int) bool { return ps[a].s < ps[b].s })
	var pos, neg, rankSum float64
	for i, p := range ps {
		if p.l > 0.5 {
			pos++
			rankSum += float64(i + 1)
		} else {
			neg++
		}
	}
	if pos == 0 || neg == 0 {
		return 0.5
	}
	return (rankSum - pos*(pos+1)/2) / (pos * neg)
}
