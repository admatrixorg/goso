// Copyright (c) 2026 MQ Global — GOSO Gateway. Clean-room implementation.

package builtin

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCreatePPTXWritesValidArchive(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GOSO_WORKSPACE", dir)
	res, err := Invoke(context.Background(), ToolCreatePPTX, map[string]any{
		"path": "deck.pptx",
		"slides": []any{
			map[string]any{"title": "Mở đầu", "bullets": []any{"một", "hai"}},
			map[string]any{"title": "Kết", "bullets": "ba\nbốn"},
		},
	}, true)
	if err != nil || res == nil || res.Status != "ok" {
		t.Fatalf("create_pptx = %+v, %v", res, err)
	}
	path := filepath.Join(dir, "default", "deck.pptx")
	f, err := zip.OpenReader(path)
	if err != nil {
		t.Fatalf("not a zip: %v", err)
	}
	defer f.Close()
	names := map[string]bool{}
	for _, zf := range f.File {
		names[zf.Name] = true
	}
	for _, want := range []string{"ppt/presentation.xml", "ppt/slides/slide1.xml", "ppt/slides/slide2.xml", "[Content_Types].xml"} {
		if !names[want] {
			t.Fatalf("missing %s in %v", want, names)
		}
	}
}

func TestCreatePPTXRejectsEscape(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GOSO_WORKSPACE", dir)
	res, err := Invoke(context.Background(), ToolCreatePPTX, map[string]any{
		"path":   "../escape.pptx",
		"slides": []any{map[string]any{"title": "x"}},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status == "ok" {
		t.Fatal("path escape was accepted")
	}
	if _, statErr := os.Stat(filepath.Join(filepath.Dir(dir), "escape.pptx")); statErr == nil {
		t.Fatal("escape wrote outside workspace")
	}
}

func TestWaitRespectsCap(t *testing.T) {
	res, err := Invoke(context.Background(), ToolWait, map[string]any{"ms": 5}, true)
	if err != nil || res == nil || res.Status != "ok" {
		t.Fatalf("wait = %+v, %v", res, err)
	}
}
