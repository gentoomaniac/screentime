package client

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/rs/zerolog/log"
)

const ttyWriteTimeout = time.Second

// ttyPath turns the TTY property of a session into a device path, refusing anything but a text
// console or a pty: the service runs as root and the name comes from outside.
func ttyPath(tty string) (string, error) {
	path := filepath.Clean(tty)
	if !strings.HasPrefix(path, "/dev/") {
		path = filepath.Join("/dev", path)
	}
	if !strings.HasPrefix(path, "/dev/tty") && !strings.HasPrefix(path, "/dev/pts/") {
		return "", fmt.Errorf("%q is not a terminal under /dev/tty* or /dev/pts/", tty)
	}
	return path, nil
}

// writeTTY writes message to the terminal without ever becoming its controlling process or
// waiting for a terminal that does not listen.
func writeTTY(tty, message string) error {
	path, err := ttyPath(tty)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NOCTTY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return writeToCharDevice(f, message)
}

func writeToCharDevice(f *os.File, message string) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeCharDevice == 0 {
		return errors.New("not a character device")
	}
	return writeWithDeadline(f, message, ttyWriteTimeout)
}

// writeWithDeadline gives up quietly if the terminal does not take the message in time: a
// terminal nobody reads (a stopped session) must not hold up enforcement. O_NONBLOCK alone
// does not do that, as Go waits for the file to become writable.
func writeWithDeadline(f *os.File, message string, timeout time.Duration) error {
	if err := f.SetWriteDeadline(time.Now().Add(timeout)); err != nil {
		return err
	}
	_, err := io.WriteString(f, message)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		log.Debug().Str("tty", f.Name()).Msg("terminal does not take the message, giving up")
		return nil
	}
	return err
}
