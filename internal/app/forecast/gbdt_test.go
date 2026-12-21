package forecast

import (
	"math"
	"testing"
)

func TestGBDTLearnsAStepAndAnInteraction(t *testing.T) {
	var X [][]float64
	var y, yb []float64
	for i := 0; i < 400; i++ {
		a, b := float64(i%20)/20, float64((i*7)%20)/20
		X = append(X, []float64{a, b, float64(i % 3)})
		v := 1.0
		if a > 0.5 {
			v = 3
		}
		if a > 0.5 && b > 0.5 {
			v = 5
		}
		y = append(y, v)
		if v > 2 {
			yb = append(yb, 1)
		} else {
			yb = append(yb, 0)
		}
	}
	m := Train(X, y, DefaultParams(Squared))
	if got := m.Predict([]float64{0.9, 0.9, 0}); math.Abs(got-5) > 0.4 {
		t.Errorf("predict(0.9,0.9) = %.2f, want ~5", got)
	}
	if got := m.Predict([]float64{0.1, 0.9, 0}); math.Abs(got-1) > 0.4 {
		t.Errorf("predict(0.1,0.9) = %.2f, want ~1", got)
	}
	if imp := m.Importance(); imp[2] > 0.05 {
		t.Errorf("noise feature importance %.2f", imp[2])
	}
	c := Train(X, yb, DefaultParams(Logistic))
	var s []float64
	for _, x := range X {
		s = append(s, c.Predict(x))
	}
	if auc := AUC(s, yb); auc < 0.95 {
		t.Errorf("AUC %.2f", auc)
	}
}
