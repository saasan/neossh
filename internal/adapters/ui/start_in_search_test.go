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
	"testing"
	"time"

	"github.com/WhiteRoseLK/neossh/internal/core/domain"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"go.uber.org/zap"
)

func startTestTUI(t *testing.T, cfg Config, servers ...domain.Server) *tui {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")

	svc := &mockServerService{servers: servers}
	app := NewTUI(zap.NewNop().Sugar(), svc, "v1.0.0", "abc", cfg).(*tui)
	app.buildComponents()
	app.buildLayout()
	app.bindEvents()
	app.loadInitialData()
	app.showStartScreen()
	return app
}

func pressMainKey(app *tui, key tcell.Key, r rune) {
	app.root.InputHandler()(tcell.NewEventKey(key, r, tcell.ModNone), func(p tview.Primitive) {
		app.app.SetFocus(p)
	})
}

func TestStartScreen_FocusesServerListByDefault(t *testing.T) {
	app := startTestTUI(t, Config{}, domain.Server{Alias: "web"})

	if !app.serverList.HasFocus() {
		t.Fatalf("expected server list to have focus, got %T", app.app.GetFocus())
	}
}

func TestStartScreen_StartInSearchTypesIntoSearchBar(t *testing.T) {
	app := startTestTUI(t, Config{StartInSearch: true}, domain.Server{Alias: "web"})

	for _, r := range "web" {
		pressMainKey(app, tcell.KeyRune, r)
	}

	if got := app.searchBar.GetText(); got != "web" {
		t.Errorf("search text = %q, want %q", got, "web")
	}
	if app.autoPingEnabled {
		t.Error("typing a search term must not toggle auto ping")
	}

	pressMainKey(app, tcell.KeyEnter, 0)
	if !app.serverList.HasFocus() {
		t.Errorf("expected Enter to move focus to server list, got %T", app.app.GetFocus())
	}
}

func TestStartScreen_StartInSearchContinuesInitialFilter(t *testing.T) {
	app := startTestTUI(t, Config{StartInSearch: true, InitialFilter: "we"}, domain.Server{Alias: "web"})

	pressMainKey(app, tcell.KeyRune, 'b')

	if got := app.searchBar.GetText(); got != "web" {
		t.Errorf("search text = %q, want %q", got, "web")
	}
}

func TestStartScreen_OnboardingTakesPrecedenceOverSearch(t *testing.T) {
	app := startTestTUI(t, Config{StartInSearch: true, SetupMode: true}, domain.Server{Alias: "web"})

	if app.searchBar.HasFocus() {
		t.Fatal("expected onboarding wizard, not the search bar, to have focus")
	}
}

func TestSearchDown_SelectsFirstServer(t *testing.T) {
	tests := []struct {
		name    string
		servers []domain.Server
		current int
		want    string
	}{
		{
			name:    "selection already on first server",
			servers: []domain.Server{{Alias: "a"}, {Alias: "b"}, {Alias: "c"}},
			current: 0,
			want:    "a",
		},
		{
			name:    "selection further down the list",
			servers: []domain.Server{{Alias: "a"}, {Alias: "b"}, {Alias: "c"}},
			current: 2,
			want:    "a",
		},
		{
			name: "pinned header is skipped",
			servers: []domain.Server{
				{Alias: "a", Group: "g", PinnedAt: time.Unix(1, 0)},
				{Alias: "b", Group: "g"},
			},
			current: 1,
			want:    "a",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := startTestTUI(t, Config{StartInSearch: true}, tt.servers...)
			app.serverList.SetCurrentItem(tt.current)

			pressMainKey(app, tcell.KeyDown, 0)

			if !app.serverList.HasFocus() {
				t.Errorf("expected Down to move focus to server list, got %T", app.app.GetFocus())
			}
			if got, _ := app.serverList.GetSelectedServer(); got.Alias != tt.want {
				t.Errorf("selected server = %q, want %q", got.Alias, tt.want)
			}
		})
	}
}
