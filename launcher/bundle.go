package main

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// The release bundle embedded at build time by build.sh: latest.json + the kerncount wheel + the three platform
// locks. bundle/ holds only a README in git; a launcher built without build.sh has no bundle and says so.
//
//go:embed all:bundle
var embeddedFiles embed.FS

func defaultBundle() fs.FS {
	sub, err := fs.Sub(embeddedFiles, "bundle")
	if err != nil {
		panic(err)
	}
	return sub
}

const releaseSchema = "kerncount.release/1"

// Release is latest.json (spec "Contracts"); unknown fields are ignored.
type Release struct {
	Schema  string           `json:"schema"`
	Version string           `json:"version"`
	Tag     string           `json:"tag"`
	Python  string           `json:"python"`
	Files   map[string]Asset `json:"files"`
}

type Asset struct {
	Name   string `json:"name"`
	Sha256 string `json:"sha256"`
}

// Release base URL; assets are <base>/download/<tag>/<name>. KERNCOUNT_UPDATE_URL replaces the base (test
// builds; the launcher prints a visible warning when it is set).
const defaultReleaseBase = "https://github.com/joe-bones/kerncount/releases"

func plainName(n string) bool {
	return n != "" && n != "." && n != ".." && !strings.ContainsAny(n, `/\:`) && !strings.Contains(n, "..")
}

func parseRelease(b []byte) (*Release, error) {
	var r Release
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("latest.json is not valid JSON: %w", err)
	}
	if r.Schema != releaseSchema {
		return nil, fmt.Errorf("latest.json schema %q is not %s", r.Schema, releaseSchema)
	}
	if !validVersion(r.Version) {
		return nil, fmt.Errorf("latest.json version %q is not X.Y.Z", r.Version)
	}
	if r.Tag == "" {
		r.Tag = "v" + r.Version
	}
	if !plainName(r.Tag) {
		return nil, fmt.Errorf("latest.json tag %q is not allowed", r.Tag)
	}
	if r.Python == "" || strings.ContainsAny(r.Python, " /\\") {
		return nil, fmt.Errorf("latest.json python %q is not allowed", r.Python)
	}
	if _, ok := r.Files["wheel"]; !ok {
		return nil, fmt.Errorf("latest.json has no wheel")
	}
	for k, a := range r.Files {
		if !plainName(a.Name) {
			return nil, fmt.Errorf("latest.json file name %q (%s) is not a plain file name", a.Name, k)
		}
		if len(a.Sha256) != 64 {
			return nil, fmt.Errorf("latest.json sha256 of %s is not 64 hex characters", a.Name)
		}
		if _, err := hex.DecodeString(a.Sha256); err != nil {
			return nil, fmt.Errorf("latest.json sha256 of %s is not hex", a.Name)
		}
	}
	return &r, nil
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func fileMatches(path, sha string) bool {
	got, err := sha256File(path)
	return err == nil && strings.EqualFold(got, sha)
}

// embeddedRelease: the release this launcher carries (nil + error if it was built without a bundle).
func (l *Launcher) embeddedRelease() (*Release, []byte, error) {
	b, err := fs.ReadFile(l.Bundle, "latest.json")
	if err != nil {
		return nil, nil, fmt.Errorf("this launcher was built without a kerncount release bundle (run launcher/build.sh)")
	}
	r, err := parseRelease(b)
	if err != nil {
		return nil, nil, fmt.Errorf("the launcher's embedded release is damaged: %w", err)
	}
	return r, b, nil
}

// ensureRelease: a valid <home>/downloads/<v>/latest.json for version v, from (1) that folder, (2) the embedded
// bundle if it is the same version, (3) the GitHub release v<v>.
func (l *Launcher) ensureRelease(v string) (*Release, error) {
	dir := l.P.DownloadsDir(v)
	path := filepath.Join(dir, "latest.json")
	if b, err := os.ReadFile(path); err == nil {
		if r, err := parseRelease(b); err == nil && r.Version == v {
			return r, nil
		}
		l.logEvent("downloads-invalid", path)
	}
	if r, b, err := l.embeddedRelease(); err == nil && r.Version == v {
		if err := writeStream(bytes.NewReader(b), path, 0o644); err != nil {
			return nil, err
		}
		return r, nil
	}
	url := l.releaseBase() + "/download/v" + v + "/latest.json"
	l.printf("Downloading the release description of kerncount %s...\n", v)
	if err := l.download(url, path); err != nil {
		return nil, fmt.Errorf("could not download %s: %w", url, err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	r, err := parseRelease(b)
	if err != nil {
		os.Remove(path)
		return nil, err
	}
	if r.Version != v {
		os.Remove(path)
		return nil, fmt.Errorf("release v%s describes version %s", v, r.Version)
	}
	return r, nil
}

// ensureAsset: <home>/downloads/<v>/<name> with the SHA-256 from latest.json, from (1) that folder, (2) the
// embedded bundle, (3) the GitHub release. Returns its path.
func (l *Launcher) ensureAsset(r *Release, key string) (string, error) {
	a, ok := r.Files[key]
	if !ok {
		return "", fmt.Errorf("release %s has no %s", r.Version, key)
	}
	dst := filepath.Join(l.P.DownloadsDir(r.Version), a.Name)
	if fileMatches(dst, a.Sha256) {
		return dst, nil
	}
	if exists(dst) {
		l.logEvent("checksum-mismatch", dst)
		os.Remove(dst)
	}
	if f, err := l.Bundle.Open(a.Name); err == nil {
		err = writeStream(f, dst, 0o644)
		f.Close()
		if err == nil && fileMatches(dst, a.Sha256) {
			return dst, nil
		}
		os.Remove(dst)
	}
	url := l.releaseBase() + "/download/" + r.Tag + "/" + a.Name
	l.printf("Downloading %s...\n", a.Name)
	if err := l.download(url, dst); err != nil {
		return "", fmt.Errorf("could not download %s: %w", url, err)
	}
	if !fileMatches(dst, a.Sha256) {
		os.Remove(dst)
		return "", fmt.Errorf("download damaged (checksum mismatch): %s", a.Name)
	}
	return dst, nil
}

func (l *Launcher) releaseBase() string {
	if u := os.Getenv("KERNCOUNT_UPDATE_URL"); u != "" {
		return strings.TrimRight(u, "/")
	}
	return defaultReleaseBase
}
