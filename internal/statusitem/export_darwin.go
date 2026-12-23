//go:build darwin

package statusitem

// This file holds the cgo-exported callback. Go requires //export functions
// to live in a file whose preamble contains no definitions, hence the split
// from statusitem_darwin.go.

import "C"

var clickHandler func()

//export goStatusItemClicked
func goStatusItemClicked() {
	if clickHandler != nil {
		// Hop off the main/AppKit thread before touching Wails runtime.
		go clickHandler()
	}
}

//export goDockReopen
func goDockReopen() {
	if clickHandler != nil {
		go clickHandler()
	}
}
