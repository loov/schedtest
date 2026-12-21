//go:build !plan9 && !386

package target

func system() string { return "host" }
