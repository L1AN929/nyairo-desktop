package main

import (
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// backendInstallState mirrors what scripts/release.json updater writes to
// <HOME>/.local/state/nyairo/install.json. Field names are part of the contract.
type backendInstallState struct {
	Current     string   `json:"current"`
	Previous    string   `json:"previous"`
	Version     string   `json:"version"`
	Transaction string   `json:"transaction"`
	Profiles    []string `json:"profiles"`
}

// backendFS is the minimal I/O surface used for validation so tests can
// substitute a pure fixture without os.FileInfo fakes.
type backendFS struct {
	stat func(string) error
	read func(string) ([]byte, error)
}

var backendVersionRE = regexp.MustCompile(`^v\d+\.\d+\.\d+(?:-(?:rc|beta|alpha)\d+)?$`)

// followedCommittedRoot returns the committed root to switch cfg.Root to.
// ok==false means leave cfg untouched.
func followedCommittedRoot(cfg Config) (string, bool) {
	return followedCommittedRootAt(cfg, installStatePathFor, backendFS{
		stat: func(p string) error { _, err := os.Stat(p); return err },
		read: os.ReadFile,
	})
}

// installStatePathFor maps to <distro HOME>/.local/state/nyairo/install.json via home UNC prefix.
func installStatePathFor(distro string) string {
	home := detectWSLHome(distro)
	if home == "" {
		return ""
	}
	return Paths{Distro: distro}.unc(home + "/.local/state/nyairo/install.json")
}

func followedCommittedRootAt(cfg Config, statePath func(string) string, io backendFS) (string, bool) {
	if explicitOverrideSet() {
		return "", false
	}
	distro := strings.TrimSpace(cfg.Distro)
	if distro == "" || validateWSLDistro(distro) != nil {
		return "", false
	}
	if cfg.Root == "" || validateWSLPosixPath(cfg.Root) != nil || path.Clean(cfg.Root) != cfg.Root {
		return "", false
	}
	installPath := statePath(distro)
	if installPath == "" {
		return "", false
	}
	if err := io.stat(filepath.Join(filepath.Dir(installPath), "pending.json")); err == nil || !os.IsNotExist(err) {
		return "", false
	}
	st, ok := readInstallState(io, installPath)
	if !ok {
		return "", false
	}
	if st.Previous == "" || st.Current == "" || st.Version == "" || strings.TrimSpace(st.Transaction) == "" {
		return "", false
	}
	if cfg.Root != st.Previous || st.Current == st.Previous {
		return "", false
	}
	if validateWSLPosixPath(st.Current) != nil || path.Clean(st.Current) != st.Current {
		return "", false
	}
	if cfg.Profile == "" || !slices.Contains(st.Profiles, cfg.Profile) {
		return "", false
	}
	if !backendVersionRE.MatchString(st.Version) {
		return "", false
	}
	if !committedRootValid(io, distro, st.Current, st.Version) {
		return "", false
	}
	return st.Current, true
}

func explicitOverrideSet() bool {
	for _, k := range []string{"NYAIRO_ROOT", "NYAIRO_PROFILE", "NYAIRO_DISTRO"} {
		if strings.TrimSpace(os.Getenv(k)) != "" {
			return true
		}
	}
	return false
}

func readInstallState(io backendFS, path string) (backendInstallState, bool) {
	var st backendInstallState
	raw, err := io.read(path)
	if err != nil {
		return st, false
	}
	if json.Unmarshal(stripUTF8BOM(raw), &st) != nil {
		return st, false
	}
	return st, true
}

// committedRootValid checks release.json version matches and the runtime marker exists.
// We check pyvenv.cfg (regular file) not the venv/bin/python symlink target: on UNC the
// Linux absolute symlink cannot be stat'd from Windows.
func committedRootValid(io backendFS, distro, root, version string) bool {
	p := Paths{Distro: distro}
	raw, err := io.read(p.unc(root + "/scripts/release.json"))
	if err != nil {
		return false
	}
	var rel struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(stripUTF8BOM(raw), &rel) != nil {
		return false
	}
	if strings.TrimSpace(rel.Version) != version {
		return false
	}
	return io.stat(p.unc(root+"/vendor/hermes/.venv/pyvenv.cfg")) == nil
}
