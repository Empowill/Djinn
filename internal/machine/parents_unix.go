//go:build linux || darwin

package machine

// listParents lists the processes with their parents, as listCommands does.
func listParents() ([]proc, error) {
	procs, _, err := listCommands()
	return procs, err
}
