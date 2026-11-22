//go:build unix

package githubauth

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func credentialPipeIdentity(f *os.File) (string, error) {
	if f == nil {
		return "", errCredentialUnavailable
	}
	fd := int(f.Fd())
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFIFO || st.Ino == 0 {
		return "", errCredentialUnavailable
	}
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	if err != nil || flags&unix.O_ACCMODE != unix.O_RDONLY {
		return "", errCredentialUnavailable
	}
	return fmt.Sprintf("%x:%x", st.Dev, st.Ino), nil
}

func verifiedCredentialPipe(f *os.File, expected string) (*os.File, error) {
	actual, err := credentialPipeIdentity(f)
	if err != nil || expected == "" || actual != expected {
		return nil, errCredentialUnavailable
	}
	return f, nil
}
