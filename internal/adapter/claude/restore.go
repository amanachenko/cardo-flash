// The removal half of the settings writer (`enroll --remove`): take out of
// ~/.claude/settings.json exactly what enrollment put in, and nothing the developer added or
// changed since. The record of what enroll changed lives in the machine's binding
// (~/.cardo-flash/client.json); the hooks are found by the server id they carry.
package claude

import (
	"bytes"
	"fmt"
	"os"
	"sort"

	"github.com/amanachenko/cardo-flash/internal/app/enroll"
)

// SettingsFile is one Claude Code settings file as a value. It is what cmd wires into the
// enrollment client (internal/app/enroll's SettingsFile interface): the adapter owns the file,
// the use case owns the flow.
type SettingsFile struct{ Path string }

// Check reports what would stop a write, without writing.
func (f SettingsFile) Check(t enroll.SettingsTarget) error { return Check(f.Path, t) }

// Write merges the telemetry env and the hooks for t's server into the file.
func (f SettingsFile) Write(t enroll.SettingsTarget) (before, after []byte, record map[string]enroll.EnvChange, err error) {
	return Write(f.Path, t)
}

// Remove takes out what enrollment put in.
func (f SettingsFile) Remove(owners []enroll.Owner, record map[string]enroll.EnvChange) (bool, error) {
	return Remove(f.Path, owners, record)
}

// Restore puts the file back to before while it still holds exactly after.
func (f SettingsFile) Restore(before, after []byte) (bool, error) {
	return Restore(f.Path, before, after)
}

// Restore puts the file back to the bytes it held before an enrollment's write, while it still
// holds exactly what that write left. Enroll calls it when the binding cannot be written after
// the settings were: a re-enrollment or --switch has already dropped the previous enrollment's
// entries, and only the old bytes bring them back. An empty before means enroll created the
// file, and it is deleted. A file that changed in between is left alone and restored is false.
func Restore(path string, before, after []byte) (restored bool, err error) {
	cur, err := os.ReadFile(path)
	if err != nil {
		return false, fmt.Errorf("read %s: %w", path, err)
	}
	if !bytes.Equal(cur, after) {
		return false, nil
	}
	if len(before) == 0 {
		if err := os.Remove(path); err != nil {
			return false, fmt.Errorf("remove %s: %w", path, err)
		}
		return true, nil
	}
	if err := writeSettings(path, before); err != nil {
		return false, err
	}
	return true, nil
}

// Remove takes the owners' hooks out of the file and puts each env key enroll changed back to
// what it held before, but only while the key still holds what enroll wrote: a value the
// developer changed since is theirs and stays. record is nil for an enrollment from before the
// record existed; then a key is taken out when it holds exactly what an owner's enrollment
// writes.
//
// When the result is the same JSON as the backup made before the first enrollment, the backup's
// own bytes are written back and the backup is deleted: exact reports that. Otherwise the backup
// stays where it is, for the developer to compare or delete. A file enrollment created and that
// holds nothing else is deleted.
func Remove(path string, owners []enroll.Owner, record map[string]enroll.EnvChange) (exact bool, err error) {
	before, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("read %s: %w", path, err)
	}
	doc, err := parseObject(before)
	if err != nil {
		return false, fmt.Errorf("parse settings.json: %w", err)
	}
	env, err := subObject(doc, "env")
	if err != nil {
		return false, err
	}
	hooks, err := subObject(doc, "hooks")
	if err != nil {
		return false, err
	}
	changed := false

	if record != nil {
		keys := make([]string, 0, len(record))
		for k := range record {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			ch := record[k]
			cur, present := env.get(k)
			switch {
			case ch.Wrote == "":
				// Enroll removed this key; put it back unless the developer set it again.
				if !present && ch.Before != nil {
					env.set(k, ch.Before)
					changed = true
				}
			case present && hashValue(cur) == ch.Wrote:
				if ch.Before != nil {
					env.set(k, ch.Before)
				} else {
					env.del(k)
				}
				changed = true
			}
		}
	} else {
		l := ledger{owners: owners, legacy: true, env: env}
		for _, k := range ownedKeys() {
			if cur, ok := env.get(k); ok && l.legacyOurs(k, cur) {
				env.del(k)
				changed = true
			}
		}
	}

	n := len(hooks.keys)
	before0 := string(hooks.compact())
	if err := dropOurHooks(hooks, owners); err != nil {
		return false, err
	}
	if string(hooks.compact()) != before0 || len(hooks.keys) != n {
		changed = true
	}
	if !changed {
		return false, nil // nothing of ours in the file: leave it untouched, not even reformatted
	}

	fresh := map[string]bool{}
	for key, sub := range map[string]*object{"env": env, "hooks": hooks} {
		if sub.empty() {
			doc.del(key)
			continue
		}
		doc.setObject(key, sub)
		fresh[key] = true
	}
	after, err := doc.render(indentOf(before), fresh, bytes.Contains(before, []byte("\r\n")))
	if err != nil {
		return false, err
	}

	backup := path + ".cardo-flash.bak"
	if orig, err := os.ReadFile(backup); err == nil && sameJSON(orig, after) {
		if err := writeSettings(path, orig); err != nil {
			return false, err
		}
		if err := os.Remove(backup); err != nil && !os.IsNotExist(err) {
			return false, fmt.Errorf("remove %s: %w", backup, err)
		}
		return true, nil
	}
	if doc.empty() {
		if _, err := os.Stat(backup); os.IsNotExist(err) {
			// Enrollment created the file and nothing else is in it: it did not exist before.
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return false, fmt.Errorf("remove %s: %w", path, err)
			}
			return true, nil
		}
	}
	return false, writeSettings(path, after)
}

// ownedKeys are the env keys an enrollment may have written: the telemetry block, then the
// headers before the endpoint (the headers count as ours only beside an owner's endpoint).
func ownedKeys() []string {
	keys := make([]string, 0, len(envKeys)+2)
	for k := range envKeys {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return append(keys, envHeadersKey, envEndpointKey)
}
