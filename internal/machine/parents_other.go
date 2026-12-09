//go:build !linux && !darwin && !windows

package machine

import "errors"

// listParents lists no process here.
func listParents() ([]proc, error) {
	return nil, errors.New("processes not listed here")
}
