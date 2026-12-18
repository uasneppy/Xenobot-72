package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// dockerfileRuntimeUser returns the USER the last build stage of a Dockerfile sets, or "" when that
// stage sets none and so keeps the user of its base image.
func dockerfileRuntimeUser(content string) string {
	user := ""
	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch strings.ToUpper(fields[0]) {
		case "FROM":
			user = ""
		case "USER":
			user = fields[1]
		}
	}
	return user
}

// dockerUserIsRoot reports whether a USER value, with or without a group, names root.
func dockerUserIsRoot(user string) bool {
	name, _, _ := strings.Cut(user, ":")
	return name == "" || name == "root" || name == "0"
}

// TestDockerImagesRunAsNonRoot proves that every Dockerfile in docker/ sets a non-root USER in its
// runtime stage. docker/goreleaser, the released image, set none and ran the bot as root.
func TestDockerImagesRunAsNonRoot(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		wantUser      string
		wantRoot      bool
	}{
		{"no user", "FROM base\nWORKDIR /app\n", "", true},
		{"numeric user and group", "FROM base\nUSER 65532:65532\n", "65532:65532", false},
		{"named user", "FROM base\nuser nonroot\n", "nonroot", false},
		{"root by name", "FROM base\nUSER root\n", "root", true},
		{"root by id", "FROM base\nUSER 0:0\n", "0:0", true},
		{"builder user does not count", "FROM golang AS builder\nUSER 1000\nFROM base\nCOPY a b\n", "", true},
		{"last user wins", "FROM base\nUSER root\nRUN true\nUSER app:app\n", "app:app", false},
	} {
		user := dockerfileRuntimeUser(tc.content)
		if user != tc.wantUser || dockerUserIsRoot(user) != tc.wantRoot {
			t.Errorf("%s: user %q root %v, want %q root %v", tc.name, user, dockerUserIsRoot(user), tc.wantUser, tc.wantRoot)
		}
	}

	entries, err := os.ReadDir("docker")
	if err != nil {
		t.Fatalf("read docker/: %v", err)
	}
	checked := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		path := filepath.Join("docker", entry.Name())
		content, err := os.ReadFile(path) // #nosec G304 - fixed repository directory
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		checked++
		if user := dockerfileRuntimeUser(string(content)); dockerUserIsRoot(user) {
			t.Errorf("%s: the runtime stage runs as root (USER %q); set a non-root USER as docker/alpine does", path, user)
		}
	}
	if checked == 0 {
		t.Fatal("found no Dockerfile in docker/")
	}
}
