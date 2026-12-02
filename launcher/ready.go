package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

const readySchema = "kerncount.ready/1"

// Ready is READY.json, written last into a version folder by `python -m kerncount.update.finalize`. The launcher
// reads only what it needs; every other field is ignored.
type Ready struct {
	Schema   string `json:"schema"`
	Version  string `json:"version"`
	Python   string `json:"python"`
	Platform string `json:"platform"`
	Selftest struct {
		Stardist *bool `json:"stardist"`
	} `json:"selftest"`
}

func readReady(dir string) (*Ready, error) {
	b, err := os.ReadFile(filepath.Join(dir, "READY.json"))
	if err != nil {
		return nil, err
	}
	var r Ready
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("READY.json is damaged: %w", err)
	}
	if r.Schema != readySchema {
		return nil, fmt.Errorf("READY.json schema %q is not %s", r.Schema, readySchema)
	}
	if r.Version != filepath.Base(dir) {
		return nil, fmt.Errorf("READY.json is for version %q, folder is %s", r.Version, filepath.Base(dir))
	}
	return &r, nil
}

// isReady: a version folder counts only with a valid READY.json and its interpreter present.
func (p Paths) isReady(v string) bool {
	if !validVersion(v) {
		return false
	}
	dir := p.VersionDir(v)
	if _, err := readReady(dir); err != nil {
		return false
	}
	return exists(pythonIn(dir))
}
