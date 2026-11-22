package executionenv

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const TaskUnitEvidenceKernel = "6.18.58-x64v3-xanmod1"

func LifecycleBootID() (string, error) {
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	v := strings.TrimSpace(string(b))
	if err != nil || !bootIDPattern.MatchString(v) {
		return "", ErrUnavailable
	}
	return v, nil
}

// Only the exact kernel release whose vendor implementation and runtime
// witness were verified is enabled; arbitrary kernels are not probed at boot.
func TaskUnitSupported() bool {
	var u unix.Utsname
	if unix.Uname(&u) != nil {
		return false
	}
	release := strings.TrimRight(string(u.Release[:]), "\x00")
	if release != TaskUnitEvidenceKernel || !strings.Contains(string(u.Version[:]), "gcc385b1") {
		return false
	}
	var fs unix.Statfs_t
	return unix.Statfs("/sys/fs/cgroup", &fs) == nil && fs.Type == unix.CGROUP2_SUPER_MAGIC
}

type TaskUnit struct {
	Identity Identity
	MainPID  int
}

func InspectTaskUnit(ctx context.Context, bootstrap Identity) (TaskUnit, error) {
	var u TaskUnit
	if bootstrap.Validate(false) != nil {
		return u, ErrUnavailable
	}
	boot, err := LifecycleBootID()
	if err != nil || boot != bootstrap.BootID {
		return u, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var out inspectionOutput
	cmd := exec.CommandContext(ctx, "/usr/bin/systemctl", "--user", "--no-pager", "--no-ask-password", "show", "--property=Id,MainPID,InvocationID,ControlGroup,ActiveState,Restart,KillMode,ExitType", "--", bootstrap.Unit)
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil || out.overflow {
		return u, ErrUnavailable
	}
	f := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(out.buffer.String(), "\n"), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return u, ErrUnavailable
		}
		if _, dup := f[k]; dup {
			return u, ErrUnavailable
		}
		f[k] = v
	}
	if len(f) != 8 || f["Id"] != bootstrap.Unit || f["ActiveState"] != "active" || f["Restart"] != "no" || f["KillMode"] != "control-group" || f["ExitType"] != "cgroup" {
		return u, ErrUnavailable
	}
	i := bootstrap
	i.InvocationID, i.ControlGroup = f["InvocationID"], f["ControlGroup"]
	if i.Validate(true) != nil || (bootstrap.InvocationID != "" && i != bootstrap) {
		return u, ErrUnavailable
	}
	pid, err := strconv.Atoi(f["MainPID"])
	if err != nil || pid < 0 {
		return u, ErrUnavailable
	}
	return TaskUnit{Identity: i, MainPID: pid}, nil
}

// StopTaskUnit is only for the application's unique, non-reusable unit ID.
// Path absence or systemctl success alone is never a stop receipt.
func StopTaskUnit(ctx context.Context, expected CgroupBinding) error {
	if _, err := InspectTaskUnit(ctx, expected.Identity); err != nil {
		return err
	}
	if b, err := BindCgroup(ctx, expected.Identity); err != nil || b != expected {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "/usr/bin/systemctl", "--user", "--no-ask-password", "stop", "--", expected.Identity.Unit).Run()
}
