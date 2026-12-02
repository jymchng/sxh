package harness

import (
	"os"

	"golang.org/x/sys/unix"
)

// cookedFd reports whether the terminal behind fd (either end of a pty)
// is in canonical mode with echo, i.e. not left in raw mode.
func cookedFd(fd int) (bool, error) {
	tio, err := unix.IoctlGetTermios(fd, ioctlGetTermios)
	if err != nil {
		return false, err
	}
	return tio.Lflag&unix.ICANON != 0 && tio.Lflag&unix.ECHO != 0, nil
}

// cookedPath is cookedFd for a tty device path.
func cookedPath(path string) (bool, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOCTTY|unix.O_NONBLOCK, 0)
	if err != nil {
		return false, err
	}
	defer f.Close()
	return cookedFd(int(f.Fd()))
}
