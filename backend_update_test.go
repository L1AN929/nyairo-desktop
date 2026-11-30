package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

type fixtureFS struct {
	files map[string][]byte
	dirs  map[string]bool
}

func (f fixtureFS) stat(p string) error {
	if f.dirs[p] || f.files[p] != nil {
		return nil
	}
	return os.ErrNotExist
}

func (f fixtureFS) read(p string) ([]byte, error) {
	if b, ok := f.files[p]; ok {
		return b, nil
	}
	return nil, os.ErrNotExist
}

func unc(distro, posix string) string { return Paths{Distro: distro}.unc(posix) }

func stateJSON(current, previous, version string, profiles ...string) []byte {
	b, _ := json.Marshal(backendInstallState{Current: current, Previous: previous, Version: version, Transaction: "txn", Profiles: profiles})
	return b
}

func releaseJSON(version string) []byte {
	b, _ := json.Marshal(map[string]string{"version": version})
	return b
}

const (
	tDistro   = "Ubuntu"
	tHome     = "/home/alice"
	tPrevious = "/root/nyairo-v090"
	tCurrent  = "/home/alice/nyairo-v091"
	tProfile  = "/home/alice/.nyairo-rc1"
	tVersion  = "v0.9.1"
)

func tInstallPath() string { return unc(tDistro, tHome+"/.local/state/nyairo/install.json") }
func tPendingPath() string { return unc(tDistro, tHome+"/.local/state/nyairo/pending.json") }
func tReleasePath() string { return unc(tDistro, tCurrent+"/scripts/release.json") }
func tPyvenvPath() string  { return unc(tDistro, tCurrent+"/vendor/hermes/.venv/pyvenv.cfg") }

func baseFS() fixtureFS {
	return fixtureFS{
		files: map[string][]byte{
			tInstallPath(): stateJSON(tCurrent, tPrevious, tVersion, tProfile),
			tReleasePath(): releaseJSON(tVersion),
			tPyvenvPath():  []byte("home = .venv\n"),
		},
		dirs: map[string]bool{},
	}
}

func TestFollowedCommittedRoot(t *testing.T) {
	// "" means expected ok==true and root==tCurrent; otherwise expected ok==false.
	cases := map[string]struct {
		mutate func(*fixtureFS)
		env    string
	}{
		"valid swap":      {},
		"pending present": {mutate: func(fs *fixtureFS) { fs.dirs[tPendingPath()] = true }},
		"no transaction": {mutate: func(fs *fixtureFS) {
			var st backendInstallState
			if err := json.Unmarshal(stateJSON(tCurrent, tPrevious, tVersion, tProfile), &st); err != nil {
				t.Fatalf("unmarshal fixture: %v", err)
			}
			st.Transaction = ""
			b, err := json.Marshal(st)
			if err != nil {
				t.Fatalf("marshal fixture: %v", err)
			}
			fs.files[tInstallPath()] = b
		}},
		"root mismatch": {mutate: func(fs *fixtureFS) { fs.files[tInstallPath()] = stateJSON(tCurrent, "/root/other", tVersion, tProfile) }},
		"profile mismatch": {mutate: func(fs *fixtureFS) {
			fs.files[tInstallPath()] = stateJSON(tCurrent, tPrevious, tVersion, "/home/other/.nyairo-rc1")
		}},
		"bad version grammar": {mutate: func(fs *fixtureFS) { fs.files[tInstallPath()] = stateJSON(tCurrent, tPrevious, "0.9.1", tProfile) }},
		"version mismatch":    {mutate: func(fs *fixtureFS) { fs.files[tReleasePath()] = releaseJSON("v0.9.0") }},
		"dirty current path": {mutate: func(fs *fixtureFS) {
			fs.files[tInstallPath()] = stateJSON("/home/alice/./nyairo", tPrevious, tVersion, tProfile)
		}},
		"missing pyvenv":    {mutate: func(fs *fixtureFS) { delete(fs.files, tPyvenvPath()) }},
		"malformed install": {mutate: func(fs *fixtureFS) { fs.files[tInstallPath()] = []byte("not json{") }},
		"explicit override": {env: "NYAIRO_ROOT=/explicit"},
	}
	for name, c := range cases {
		c := c
		t.Run(name, func(t *testing.T) {
			if c.env != "" {
				kv := c.env
				i := 0
				for i < len(kv) && kv[i] != '=' {
					i++
				}
				t.Setenv(kv[:i], kv[i+1:])
			}
			fs := baseFS()
			if c.mutate != nil {
				c.mutate(&fs)
			}
			cfg := Config{Distro: tDistro, Root: tPrevious, Profile: tProfile}
			got, ok := followedCommittedRootAt(cfg, func(string) string { return tInstallPath() }, backendFS{stat: fs.stat, read: fs.read})
			if name == "valid swap" {
				if !ok || got != tCurrent {
					t.Fatalf("ok=%v root=%q, want ok=true root=%q", ok, got, tCurrent)
				}
				return
			}
			if ok {
				t.Fatalf("unexpected match: root=%q", got)
			}
		})
	}
}

var _ = filepath.Join
