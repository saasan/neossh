// Copyright 2025.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package services

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SessionLogDirEnv names the environment variable holding the directory where
// interactive SSH sessions are recorded. Recording is off when it is empty.
const SessionLogDirEnv = "NEOSSH_SESSION_LOG_DIR"

// sessionLogTimeFormat is the timestamp layout used in session log file names.
const sessionLogTimeFormat = "20060102_150405"

// syncWriter serializes writes coming from the stdout and stderr copy goroutines.
type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (sw *syncWriter) Write(p []byte) (int, error) {
	sw.mu.Lock()
	defer sw.mu.Unlock()
	return sw.w.Write(p)
}

// sessionLogDir returns the configured session log directory with a leading ~ expanded,
// or "" when session logging is disabled.
func sessionLogDir() (string, error) {
	dir := strings.TrimSpace(os.Getenv(SessionLogDirEnv))
	if dir == "" {
		return "", nil
	}
	if dir == "~" || strings.HasPrefix(dir, "~/") || strings.HasPrefix(dir, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("session log: resolve home directory: %w", err)
		}
		dir = filepath.Join(home, dir[1:])
	}
	return dir, nil
}

// sanitizeLogName makes an alias safe to use as part of a file name.
func sanitizeLogName(alias string) string {
	var b strings.Builder
	for _, r := range alias {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '.', r == '-', r == '_', r == '@':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	name := strings.Trim(b.String(), ".")
	if name == "" {
		return "unknown"
	}
	return name
}

// createSessionLogFile creates a new log file named <alias>_<timestamp>.log in dir.
// A numeric suffix is added when a file with that name already exists.
func createSessionLogFile(dir, alias string, now time.Time) (*os.File, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("session log: create directory %s: %w", dir, err)
	}
	base := sanitizeLogName(alias) + "_" + now.Format(sessionLogTimeFormat)
	for i := 0; i < 100; i++ {
		name := base
		if i > 0 {
			name += "_" + strconv.Itoa(i)
		}
		path := filepath.Join(dir, name+".log")
		//nolint:gosec // G304: path is built from the user-configured log directory
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("session log: create file %s: %w", path, err)
		}
	}
	return nil, fmt.Errorf("session log: too many log files named %s in %s", base, dir)
}

// openSessionLog opens a log file for an interactive session when session logging is enabled.
// It returns a nil file when logging is disabled or unsupported on this platform.
func (s *serverService) openSessionLog(alias string) (*os.File, error) {
	dir, err := sessionLogDir()
	if err != nil || dir == "" {
		return nil, err
	}
	if runtime.GOOS == "windows" {
		// Windows OpenSSH reads the console size from stdout: piping it would break the session.
		s.logger.Warnw("session logging is not supported on Windows; ignoring", "env", SessionLogDirEnv)
		return nil, nil
	}
	f, err := createSessionLogFile(dir, alias, time.Now())
	if err != nil {
		return nil, err
	}
	s.logger.Infow("recording ssh session", "alias", alias, "file", f.Name())
	return f, nil
}

// attachSessionIO wires the command to the terminal and, when record is true and session
// logging is enabled, tees its stdout and stderr into a per-session log file.
// The returned function closes the log.
func (s *serverService) attachSessionIO(alias string, cmd *exec.Cmd, stderrBuf io.Writer, record bool) (func(), error) {
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = io.MultiWriter(os.Stderr, stderrBuf)
	if !record {
		return func() {}, nil
	}

	logFile, err := s.openSessionLog(alias)
	if err != nil {
		return func() {}, err
	}
	if logFile == nil {
		return func() {}, nil
	}

	fmt.Fprintf(os.Stderr, "logging to: %s\n", logFile.Name())
	lw := &syncWriter{w: logFile}
	// ssh decides on a remote PTY and reads the window size from stdin, which stays the
	// terminal, so only the output side is piped through neossh.
	cmd.Stdout = io.MultiWriter(os.Stdout, lw)
	cmd.Stderr = io.MultiWriter(os.Stderr, stderrBuf, lw)
	return func() {
		if err := logFile.Close(); err != nil {
			s.logger.Warnw("failed to close session log", "file", logFile.Name(), "error", err)
		}
	}, nil
}
