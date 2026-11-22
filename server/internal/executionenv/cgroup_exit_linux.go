package executionenv

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

type CgroupNode struct{ Device, Inode uint64 }

type CgroupBinding struct {
	Identity      Identity
	Parent, Group CgroupNode
}

func (b CgroupBinding) valid() bool {
	return b.Identity.Validate(true) == nil && b.Parent.Inode != 0 &&
		b.Group.Inode != 0 && b.Parent != b.Group && b.Parent.Device == b.Group.Device
}

// CgroupExitReceipt is metadata for the trusted runtime journal, not caller
// input. The journal must bind it to the previously pinned runtime.
type CgroupExitReceipt struct {
	Binding CgroupBinding
	Watch   int
	Event   []byte
}

func (r CgroupExitReceipt) ValidFor(b CgroupBinding) bool {
	if !b.valid() || r.Binding != b || r.Watch <= 0 || len(r.Event) > 512 {
		return false
	}
	events := removalEvents{watch: r.Watch, unit: b.Identity.Unit}
	return events.observe(r.Event, true) == nil && bytes.Equal(events.event, r.Event) && len(events.event) != 0
}

type removalEvents struct {
	watch int
	unit  string
	event []byte
	lost  bool
}

func (r *removalEvents) observe(records []byte, armed bool) (err error) {
	defer func() {
		if err != nil {
			r.lost = true
		}
	}()
	if r.lost {
		return ErrUnavailable
	}
	for len(records) != 0 {
		if len(records) < unix.SizeofInotifyEvent {
			return ErrUnavailable
		}
		wd := int32(binary.NativeEndian.Uint32(records))
		mask := binary.NativeEndian.Uint32(records[4:])
		size := binary.NativeEndian.Uint32(records[12:])
		if size > 256 || int(size) > len(records)-unix.SizeofInotifyEvent {
			return ErrUnavailable
		}
		next := unix.SizeofInotifyEvent + int(size)
		raw := records[:next]
		name := raw[unix.SizeofInotifyEvent:]
		records = records[next:]
		if int(wd) != r.watch || mask&(unix.IN_Q_OVERFLOW|unix.IN_IGNORED|unix.IN_UNMOUNT|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF) != 0 {
			return ErrUnavailable
		}
		i := bytes.IndexByte(name, 0)
		if i < 0 || i == 0 || len(bytes.Trim(name[i:], "\x00")) != 0 {
			return ErrUnavailable
		}
		if string(name[:i]) != r.unit {
			continue
		}
		if !armed || len(r.event) != 0 || mask != unix.IN_DELETE|unix.IN_ISDIR {
			return ErrUnavailable
		}
		r.event = bytes.Clone(raw)
	}
	return nil
}

func (r *removalEvents) receipt(binding CgroupBinding) CgroupExitReceipt {
	if r.lost || len(r.event) == 0 {
		return CgroupExitReceipt{}
	}
	return CgroupExitReceipt{Binding: binding, Watch: r.watch, Event: r.event}
}

type cgroupPins struct {
	root, parent, group int
	parentPath          string
	binding             CgroupBinding
}

func node(fd int) (CgroupNode, error) {
	var s unix.Stat_t
	err := unix.Fstat(fd, &s)
	return CgroupNode{Device: uint64(s.Dev), Inode: uint64(s.Ino)}, err
}

func (p *cgroupPins) close() {
	for _, fd := range []int{p.group, p.parent, p.root} {
		if fd >= 0 {
			_ = unix.Close(fd)
		}
	}
}

func pinCgroup(ctx context.Context, identity Identity) (_ *cgroupPins, err error) {
	if identity.Validate(true) != nil {
		return nil, ErrUnavailable
	}
	proc, err := openInspectionDirectory(ctx, "/proc")
	if err != nil {
		return nil, err
	}
	defer unix.Close(proc)
	if verifiedInspectionFS(proc, unix.PROC_SUPER_MAGIC) != nil {
		return nil, ErrUnavailable
	}
	bootDir, err := walkInspectionDirectory(ctx, proc, "sys/kernel/random")
	if err != nil {
		return nil, err
	}
	boot, err := readInspectionFile(ctx, bootDir, "boot_id", 128)
	unix.Close(bootDir)
	if err != nil || boot != identity.BootID+"\n" {
		return nil, ErrUnavailable
	}
	p := &cgroupPins{root: -1, parent: -1, group: -1, parentPath: strings.TrimPrefix(filepath.Dir(identity.ControlGroup), "/")}
	defer func() {
		if err != nil {
			p.close()
		}
	}()
	p.root, err = openInspectionDirectory(ctx, "/sys/fs/cgroup")
	if err != nil || verifiedInspectionFS(p.root, unix.CGROUP2_SUPER_MAGIC) != nil {
		return nil, ErrUnavailable
	}
	p.parent, err = walkInspectionDirectory(ctx, p.root, p.parentPath)
	if err != nil || verifiedInspectionFS(p.parent, unix.CGROUP2_SUPER_MAGIC) != nil {
		return nil, ErrUnavailable
	}
	p.group, err = walkInspectionDirectory(ctx, p.parent, identity.Unit)
	if err != nil || verifiedInspectionFS(p.group, unix.CGROUP2_SUPER_MAGIC) != nil {
		return nil, ErrUnavailable
	}
	a, err := node(p.parent)
	if err != nil {
		return nil, err
	}
	b, err := node(p.group)
	if err != nil {
		return nil, err
	}
	p.binding = CgroupBinding{Identity: identity, Parent: a, Group: b}
	if !p.binding.valid() {
		return nil, ErrUnavailable
	}
	return p, nil
}

// BindCgroup pins the group matched by a trusted unit invocation observer.
// The caller must confirm that invocation around the pin and persist it.
func BindCgroup(ctx context.Context, identity Identity) (CgroupBinding, error) {
	p, err := pinCgroup(ctx, identity)
	if err != nil {
		return CgroupBinding{}, err
	}
	defer p.close()
	return p.binding, nil
}

// CgroupExitWatch continues to witness the original group even while the
// RPC transport is failing. Its owner serializes Stop and Close.
type CgroupExitWatch struct {
	pins          *cgroupPins
	fd            int
	events        removalEvents
	stopAttempted bool
	stopErr       error
}

func ArmCgroupExit(ctx context.Context, expected CgroupBinding) (_ *CgroupExitWatch, err error) {
	if !expected.valid() {
		return nil, ErrUnavailable
	}
	p, err := pinCgroup(ctx, expected.Identity)
	if err != nil {
		return nil, err
	}
	w := &CgroupExitWatch{pins: p, fd: -1}
	defer func() {
		if err != nil {
			w.Close()
		}
	}()
	if p.binding != expected {
		return nil, ErrUnavailable
	}
	w.fd, err = unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, err
	}
	mask := uint32(unix.IN_ONLYDIR | unix.IN_DELETE | unix.IN_CREATE | unix.IN_MOVED_FROM | unix.IN_MOVED_TO | unix.IN_DELETE_SELF | unix.IN_MOVE_SELF | unix.IN_UNMOUNT)
	wd, err := unix.InotifyAddWatch(w.fd, fmt.Sprintf("/proc/self/fd/%d", p.parent), mask)
	if err != nil {
		return nil, err
	}
	if !sameInspectionDirectory(ctx, p.root, p.parentPath, p.parent) || !sameInspectionDirectory(ctx, p.parent, expected.Identity.Unit, p.group) {
		return nil, ErrUnavailable
	}
	w.events = removalEvents{watch: wd, unit: expected.Identity.Unit}
	if err = w.drain(ctx, false); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *CgroupExitWatch) Close() {
	if w == nil {
		return
	}
	if w.fd >= 0 {
		unix.Close(w.fd)
		w.fd = -1
	}
	if w.pins != nil {
		w.pins.close()
		w.pins = nil
	}
}

func (w *CgroupExitWatch) drain(ctx context.Context, armed bool) error {
	if w.events.lost {
		return ErrUnavailable
	}
	buf := make([]byte, 16*1024)
	for n := 0; n < 16; n++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		size, err := unix.Read(w.fd, buf)
		if errors.Is(err, unix.EAGAIN) {
			return nil
		}
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			w.events.lost = true
			return err
		}
		if size <= 0 {
			w.events.lost = true
			return ErrUnavailable
		}
		if err := w.events.observe(buf[:size], armed); err != nil {
			return err
		}
	}
	w.events.lost = true
	return ErrUnavailable
}

func (w *CgroupExitWatch) waitForDeletion(ctx context.Context) error {
	fds := []unix.PollFd{{Fd: int32(w.fd), Events: unix.POLLIN}}
	deadline, _ := ctx.Deadline()
	for {
		if err := w.drain(ctx, true); err != nil {
			return err
		}
		if len(w.events.event) != 0 {
			return nil
		}
		// The short poll bound also observes parent cancellation even when
		// there is no readable event and its deadline is farther away.
		wait := min(time.Until(deadline), 100*time.Millisecond)
		if wait <= 0 {
			return context.DeadlineExceeded
		}
		_, err := unix.Poll(fds, int((wait+time.Millisecond-1)/time.Millisecond))
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil || fds[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
			w.events.lost = true
			return errors.Join(ErrUnavailable, err)
		}
	}
}

// Stop must be called only after that run's dispatch has been irrevocably
// closed. Its callback revalidates the actual original unit invocation. A
// deletion already witnessed on the continuous pin also proves group exit.
func (w *CgroupExitWatch) Stop(ctx context.Context, stop func(context.Context) error) (CgroupExitReceipt, error) {
	var none CgroupExitReceipt
	if w == nil || w.fd < 0 || stop == nil {
		return none, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if err := w.drain(ctx, true); err != nil {
		return none, err
	}
	if len(w.events.event) == 0 && !w.stopAttempted {
		w.stopAttempted = true
		w.stopErr = stop(ctx)
	}
	failed := func(err error) (CgroupExitReceipt, error) { return none, errors.Join(w.stopErr, err) }
	// The unit may have become inactive as a rejected gate exited,
	// even though kernfs has not delivered the original deletion yet.
	// Keep the same watch; never retry a possibly issued stop job.
	if err := w.waitForDeletion(ctx); err != nil {
		return failed(err)
	}
	p := w.pins
	proof := w.events.receipt(p.binding)
	if !proof.ValidFor(p.binding) || !sameInspectionDirectory(ctx, p.root, p.parentPath, p.parent) {
		return failed(ErrUnavailable)
	}
	// Absence is only a sanity check after a continuous positive witness.
	next, err := unix.Openat(p.parent, p.binding.Identity.Unit, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if next >= 0 {
		unix.Close(next)
	}
	if !errors.Is(err, unix.ENOENT) {
		return failed(ErrUnavailable)
	}
	if err := w.drain(ctx, true); err != nil {
		return failed(err)
	}
	return proof, nil
}

// ObserveCgroupRemoval begins a new witness only for a still-verifiable
// group. This never fabricates proof for a group missing on restart.
func ObserveCgroupRemoval(ctx context.Context, expected CgroupBinding, stop func(context.Context) error) (CgroupExitReceipt, error) {
	if stop == nil {
		return CgroupExitReceipt{}, ErrUnavailable
	}
	w, err := ArmCgroupExit(ctx, expected)
	if err != nil {
		return CgroupExitReceipt{}, err
	}
	defer w.Close()
	return w.Stop(ctx, stop)
}
