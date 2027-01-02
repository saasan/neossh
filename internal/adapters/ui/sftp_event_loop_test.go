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

package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const sftpUITimeout = 3 * time.Second

// startSFTPManager runs a manager inside a live event loop, because updates
// queued from the UI goroutine only deadlock while the loop is running.
func startSFTPManager(t *testing.T, leftDir, rightDir string) (*tview.Application, *SFTPManager) {
	t.Helper()

	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatalf("failed to init screen: %v", err)
	}
	screen.SetSize(160, 40)

	left, err := NewLocalFileSource(leftDir)
	if err != nil {
		t.Fatalf("failed to create left source: %v", err)
	}
	right, err := NewLocalFileSource(rightDir)
	if err != nil {
		t.Fatalf("failed to create right source: %v", err)
	}

	app := tview.NewApplication().SetScreen(screen)
	mgr := NewSFTPManager(app, left, right)
	app.SetRoot(mgr, true)
	mgr.updateFocus()

	go func() { _ = app.Run() }()
	t.Cleanup(app.Stop)
	return app, mgr
}

// onUI runs fn on the UI goroutine and fails the test if the UI is frozen.
func onUI(t *testing.T, app *tview.Application, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		app.QueueUpdate(fn)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(sftpUITimeout):
		t.Fatal("UI is frozen")
	}
}

func waitForSFTPStatus(t *testing.T, app *tview.Application, mgr *SFTPManager, want string) {
	t.Helper()
	deadline := time.Now().Add(sftpUITimeout)
	var got string
	for time.Now().Before(deadline) {
		onUI(t, app, func() { got = mgr.statusText.GetText(true) })
		if strings.Contains(got, want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("status = %q, want it to contain %q", got, want)
}

func pressKey(app *tview.Application, key tcell.Key, r rune) {
	app.QueueEvent(tcell.NewEventKey(key, r, tcell.ModNone))
}

func writeSFTPTestFile(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "data.txt"), []byte(content), 0o600); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}
}

func assertSFTPTestFile(t *testing.T, dir, want string) {
	t.Helper()
	//nolint:gosec // G304: path is inside a test temp dir
	got, err := os.ReadFile(filepath.Join(dir, "data.txt"))
	if err != nil {
		t.Fatalf("failed to read destination file: %v", err)
	}
	if string(got) != want {
		t.Errorf("destination content = %q, want %q", got, want)
	}
}

func TestSFTPManager_StaysResponsiveAfterTransfer(t *testing.T) {
	tests := []struct {
		name     string
		key      rune
		download bool
	}{
		{name: "upload", key: 'u'},
		{name: "download", key: 'd', download: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			leftDir, rightDir := t.TempDir(), t.TempDir()
			srcDir, dstDir := leftDir, rightDir
			if tt.download {
				srcDir, dstDir = rightDir, leftDir
			}
			writeSFTPTestFile(t, srcDir, "new")
			app, mgr := startSFTPManager(t, leftDir, rightDir)

			onUI(t, app, func() {
				mgr.leftTable.Select(2, 0)
				mgr.rightTable.Select(2, 0)
			})
			pressKey(app, tcell.KeyRune, tt.key)

			waitForSFTPStatus(t, app, mgr, "Successfully transferred data.txt")
			assertSFTPTestFile(t, dstDir, "new")
		})
	}
}

func TestSFTPManager_StaysResponsiveAfterFailedTransfer(t *testing.T) {
	leftDir, rightDir := t.TempDir(), t.TempDir()
	writeSFTPTestFile(t, leftDir, "new")
	app, mgr := startSFTPManager(t, leftDir, rightDir)

	onUI(t, app, func() { mgr.leftTable.Select(2, 0) })
	if err := os.Remove(filepath.Join(leftDir, "data.txt")); err != nil {
		t.Fatalf("failed to remove source file: %v", err)
	}
	pressKey(app, tcell.KeyRune, 'u')

	waitForSFTPStatus(t, app, mgr, "Transfer failed")
}

func TestSFTPManager_StaysResponsiveWhenNoFileIsSelected(t *testing.T) {
	app, mgr := startSFTPManager(t, t.TempDir(), t.TempDir())

	pressKey(app, tcell.KeyRune, 'u')

	waitForSFTPStatus(t, app, mgr, "Please select a file")
}

func TestSFTPManager_StaysResponsiveAfterOverwritePrompt(t *testing.T) {
	tests := []struct {
		name        string
		moveRight   bool
		wantStatus  string
		wantContent string
	}{
		{name: "overwrite", wantStatus: "Successfully transferred data.txt", wantContent: "new"},
		{name: "cancel", moveRight: true, wantStatus: "Transfer canceled", wantContent: "old"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			leftDir, rightDir := t.TempDir(), t.TempDir()
			writeSFTPTestFile(t, leftDir, "new")
			writeSFTPTestFile(t, rightDir, "old")
			app, mgr := startSFTPManager(t, leftDir, rightDir)

			onUI(t, app, func() { mgr.leftTable.Select(2, 0) })
			pressKey(app, tcell.KeyRune, 'u')

			deadline := time.Now().Add(sftpUITimeout)
			for prompted := false; !prompted; {
				if time.Now().After(deadline) {
					t.Fatal("overwrite prompt did not appear")
				}
				focused := app.GetFocus()
				_, prompted = focused.(*tview.Button)
				time.Sleep(10 * time.Millisecond)
			}
			if tt.moveRight {
				pressKey(app, tcell.KeyTab, 0)
			}
			pressKey(app, tcell.KeyEnter, 0)

			waitForSFTPStatus(t, app, mgr, tt.wantStatus)
			assertSFTPTestFile(t, rightDir, tt.wantContent)
		})
	}
}
