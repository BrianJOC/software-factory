package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const handDir = ".trellis/tickets/HND-2026-0042/"

func TestGardenPlanning(t *testing.T) {
	installTools(t)
	t.Run("prepared-infra", func(t *testing.T) {
		g := freshGarden(t)
		g.start("infra-change")
		g.approve("handoff_approval")
		g.stage("architecture_approval")
		if g.next().Action != "human_approval" {
			t.Fatal(g.state().LastMessage)
		}
	})
	t.Run("old-handoff", func(t *testing.T) {
		g := freshGarden(t)
		g.file(ticketRel, strings.ReplaceAll(strings.ReplaceAll(gardenTicket, "HND-2026-0042", "HND-2026-0041"), "DEC-001", "DEC-777"))
		g.file(handDir+"tr-demo01.md", gardenTicket)
		g.build("tier-3-heavy")
		g.work("verify_live_runtime")
		if len(g.next().ReviewRequests) != 3 {
			t.Fatal(g.state().LastMessage)
		}
	})
	for _, name := range []string{"wrong-parent", "missing-dependency", "duplicate", "symlink"} {
		t.Run(name, func(t *testing.T) {
			g := freshGarden(t)
			ticket := gardenTicket
			switch name {
			case "wrong-parent":
				ticket = strings.Replace(ticket, "0042", "0041", 1)
			case "duplicate":
				g.file(handDir+"another.md", gardenTicket)
			case "missing-dependency":
				ticket = strings.Replace(ticket, "dependencies: []", "dependencies:\n  - target_id: tr-other1\n    type: blocks", 1)
			case "symlink":
				if err := os.Symlink(t.TempDir(), filepath.Join(g.root, handDir)); err != nil {
					t.Fatal(err)
				}
			}
			g.file(handDir+"tr-demo01.md", ticket)
			out := g.cmd(map[string]int{"wrong-parent": 2, "duplicate": 2, "missing-dependency": 1, "symlink": 2}[name], "verify-gate", "decision-coverage", "--handoff", handRel, "--tickets", ".trellis/tickets/")
			if strings.Contains(out, "\"overall_status\": \"VERIFIED\"") {
				t.Fatal("invalid handoff accepted")
			}
		})
	}
	t.Run("dirty", func(t *testing.T) {
		g := freshGarden(t)
		g.file("extra.txt", "unexpected")
		out := g.cmd(2, "verify-gate", "tier3", "--handoff", handRel, "--ticket", ticketRel)
		if !strings.Contains(out, "checkout must remain clean") {
			t.Fatal(out)
		}
	})
	t.Run("newline", func(t *testing.T) {
		g := freshGarden(t)
		dir := filepath.Join(t.TempDir(), "garden\nspace")
		if err := os.Rename(g.root, dir); err != nil {
			t.Fatal(err)
		}
		g.root = dir
		g.cmd(0, "verify-gate", "tier3", "--handoff", handRel, "--ticket", ticketRel)
	})
}

func TestGardenPlanningStale(t *testing.T) {
	installTools(t)
	for _, dir := range []string{".trellis/tickets/", handDir} {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			g := freshGarden(t)
			g.file(dir+"tr-demo01.md", strings.Replace(gardenTicket, "0042", "0041", 1))
			g.cmd(2, "verify-gate", "decision-coverage", "--handoff", handRel, "--tickets", dir)
		})
	}
}
