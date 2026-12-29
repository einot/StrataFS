package harness

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// mountLine is the mount command as strata prints it. Only this exact form is
// taken, and only its options are used.
var mountLine = regexp.MustCompile(`(?m)^  sudo mount -t nfs -o ([a-z0-9,=]+) 127\.0\.0\.1:/ /tmp/strata-mnt$`)

// ParseMountLine finds the mount command in what strata prints.
func ParseMountLine(output string) (options string, port int, err error) {
	found := mountLine.FindAllStringSubmatch(output, -1)
	if len(found) != 1 {
		return "", 0, fmt.Errorf("strata printed %d mount commands of the expected form, and not 1", len(found))
	}
	options = found[0][1]

	for _, option := range strings.Split(options, ",") {
		text, ok := strings.CutPrefix(option, "port=")
		if !ok {
			continue
		}
		if port != 0 {
			return "", 0, fmt.Errorf("the mount options %q have more than one port", options)
		}
		port, err = strconv.Atoi(text)
		if err != nil || port < 1 || port > 65535 {
			return "", 0, fmt.Errorf("the mount options %q have a port that is no port number", options)
		}
	}
	if port == 0 {
		return "", 0, fmt.Errorf("the mount options %q have no port", options)
	}
	return options, port, nil
}

// MountsBelow gives the mount points at or below dir, the deepest first.
// dir is a resolved path.
//
// Each is given once, also if several mounts lie on it. A path is given as
// mountinfo writes it, with its escapes.
func MountsBelow(mountinfo, dir string) []string {
	prefix := strings.TrimSuffix(dir, "/") + "/"
	var points []string
	seen := make(map[string]bool)
	for _, line := range strings.Split(mountinfo, "\n") {
		m, err := parseMount(line)
		if err != nil || seen[m.point] {
			continue
		}
		if m.point == dir || strings.HasPrefix(m.point, prefix) {
			seen[m.point] = true
			points = append(points, m.point)
		}
	}
	sort.SliceStable(points, func(i, j int) bool {
		return strings.Count(points[i], "/") > strings.Count(points[j], "/")
	})
	return points
}

// mount is one line of mountinfo.
type mount struct {
	point   string
	fstype  string // "" if the line has none
	options string // those of the mount, then those of the filesystem
}

// parseMount reads one line as proc_pid_mountinfo(5) describes it. It asks
// only for the mount point, so that a line it does not understand in full can
// still keep files from being deleted.
func parseMount(line string) (mount, error) {
	fields := strings.Fields(line)
	if len(fields) < 5 {
		return mount{}, errors.New("no line of mountinfo")
	}
	m := mount{point: fields[4]}
	if len(fields) > 5 {
		m.options = fields[5]
	}
	// Any number of optional fields comes before the "-".
	for i := 6; i < len(fields); i++ {
		if fields[i] != "-" {
			continue
		}
		if i+1 < len(fields) {
			m.fstype = fields[i+1]
		}
		if i+3 < len(fields) {
			m.options += "," + fields[i+3]
		}
		break
	}
	return m, nil
}

// mountAt gives the mount that is on top at point.
func mountAt(mountinfo, point string) (mount, bool) {
	var top mount
	found := false
	for _, line := range strings.Split(mountinfo, "\n") {
		if m, err := parseMount(line); err == nil && m.point == point {
			top, found = m, true
		}
	}
	return top, found
}
