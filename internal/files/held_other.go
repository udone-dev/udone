//go:build !windows

package files

// held reports false: only Windows refuses a rename while a file under it is
// open.
func held(error) bool { return false }
