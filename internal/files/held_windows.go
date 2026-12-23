package files

import (
	"errors"

	"golang.org/x/sys/windows"
)

// held reports whether err is how Windows refuses a rename while another
// process has a file under it open.
func held(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_SHARING_VIOLATION)
}
