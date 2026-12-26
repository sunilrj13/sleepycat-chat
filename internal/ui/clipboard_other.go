//go:build !windows

package ui

import (
	"context"

	"golang.design/x/clipboard"
)

type clipContent struct {
	kind     string // "image", "files", "text"
	pngBytes []byte
	paths    []string
	text     string
}

func readClipboardContent() (clipContent, error) {
	if !clipReady {
		return clipContent{}, nil
	}
	if b, _ := clipboard.Read(context.Background(), clipboard.FmtImage); len(b) > 0 {
		return clipContent{kind: "image", pngBytes: b}, nil
	}
	if files, _ := clipboard.Read(context.Background(), clipboard.FmtFiles); len(files) > 0 {
		if paths := droppedPaths(string(files), "text/uri-list"); len(paths) > 0 {
			return clipContent{kind: "files", paths: paths}, nil
		}
	}
	if txt, _ := clipboard.Read(context.Background(), clipboard.FmtText); len(txt) > 0 {
		return clipContent{kind: "text", text: string(txt)}, nil
	}
	return clipContent{}, nil
}
