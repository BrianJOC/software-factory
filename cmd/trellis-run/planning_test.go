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

func TestGardenPlanningIsolation(t *testing.T) {
	installTools(t)
	t.Run("handoff-swap", func(t *testing.T) {
		g := freshGarden(t)
		g.start("infra-change")
		g.approve("handoff_approval")
		g.approve("architecture_approval")
		g.stage("slice_graph")
		g.file(handRel, strings.ReplaceAll(gardenHandoff, "0042", "0041"))
		g.file(strings.Replace(handDir, "0042", "0041", 1)+"tr-demo01.md", strings.ReplaceAll(gardenTicket, "0042", "0041"))
		if g.next().Action != "inspect" {
			t.Error("different handoff inherited approvals")
		}
		g.cmd(1, "trellis-run", "complete-stage", "--run", "garden", "--stage", "slice_graph")
	})
	t.Run("mixed-directories", func(t *testing.T) {
		g := freshGarden(t)
		g.file(ticketRel, strings.ReplaceAll(gardenTicket, "tr-demo01", "tr-other1"))
		active := handDir + "tr-demo01.md"
		g.file(active, strings.Replace(gardenTicket, "dependencies: []", "dependencies:\n  - target_id: tr-other1\n    type: blocks", 1))
		for _, paths := range []string{".trellis/tickets," + handDir, ticketRel + "," + active, ticketRel} {
			g.cmd(2, "verify-gate", "decision-coverage", "--tickets", paths, "--handoff", handRel)
		}
		g.file(handDir+"tr-other1.md", strings.ReplaceAll(gardenTicket, "tr-demo01", "tr-other1"))
		g.cmd(0, "verify-gate", "decision-coverage", "--tickets", active+","+handDir+"tr-other1.md", "--handoff", handRel)
	})
}

func TestGardenPlanningTier2Swap(t *testing.T) {
	installTools(t)
	g := freshGarden(t)
	g.start("tier-2-standard")
	g.approve("spec_approval_gate")
	g.stage("slice_graph")
	g.file(handRel, strings.ReplaceAll(gardenHandoff, "0042", "0041"))
	g.file(strings.Replace(handDir, "0042", "0041", 1)+"tr-demo01.md", strings.ReplaceAll(gardenTicket, "0042", "0041"))
	if g.next().Action != "inspect" {
		t.Error("Tier 2 reused an approval on a different handoff")
	}
	g.cmd(1, "trellis-run", "complete-stage", "--run", "garden", "--stage", "slice_graph")
}

func TestGardenPlanningMembers(t *testing.T) {
	installTools(t)
	for _, kind := range []string{"hidden", "redirected", "standalone", "archive", "external-link", "external-dir"} {
		t.Run(kind, func(t *testing.T) {
			g := freshGarden(t)
			h := handRel
			first := handDir + "tr-demo01.md"
			other := strings.ReplaceAll(gardenTicket, "tr-demo01", "tr-other1")
			g.file(first, strings.Replace(gardenTicket, "dependencies: []", "dependencies:\n  - target_id: tr-other1\n    type: blocks", 1))
			var list string
			switch kind {
			case "archive", "external-link", "external-dir":
				h = "handoff.yaml"
				g.file(h, gardenHandoff)
				list = handDir + "archive/tr-demo01.md"
				if kind == "archive" {
					g.file(list, gardenTicket)
					break
				}
				dir := t.TempDir()
				target := filepath.Join(dir, "tr-demo01.md")
				testFile(t, target, gardenTicket)
				link := handDir + "tr-old.md"
				list = link
				if kind == "external-dir" {
					link, target = handDir + "archive", dir
					list = link + "/tr-demo01.md"
				}
				if err := os.Symlink(target, filepath.Join(g.root, link)); err != nil {
					t.Fatal(err)
				}
			case "hidden":
				g.file(handDir+".draft.md", other)
				list = first + "," + handDir + ".draft.md"
			case "standalone":
				g.file(ticketRel, other)
				h = "handoff.yaml"
				g.file(h, gardenHandoff)
				list = ".trellis/tickets," + handDir
			case "redirected":
				outer := t.TempDir()
				testFile(t, filepath.Join(outer, "inner", "marker"), "ok")
				testFile(t, filepath.Join(outer, "other.md"), other)
				if err := os.Symlink(filepath.Join(outer, "inner"), filepath.Join(g.root, handDir, "link")); err != nil {
					t.Fatal(err)
				}
				list = first + "," + handDir + "link/../other.md"
			}
			g.cmd(2, "verify-gate", "decision-coverage", "--handoff", h, "--tickets", list)
		})
	}
}

func TestGardenPlanningFlatMembers(t *testing.T) {
	installTools(t)
	g := freshGarden(t)
	g.file(ticketRel, strings.Replace(gardenTicket, "dependencies: []", "dependencies:\n  - target_id: tr-other1\n    type: blocks", 1))
	other := strings.ReplaceAll(gardenTicket, "tr-demo01", "tr-other1")
	for _, name := range []string{".draft.md", "scratch.txt"} {
		p := ".trellis/tickets/" + name
		g.file(p, other)
		g.cmd(2, "verify-gate", "decision-coverage", "--handoff", handRel, "--tickets", ticketRel+","+p)
	}
	g.file(".trellis/tickets/tr-other1.md", other)
	g.cmd(0, "verify-gate", "decision-coverage", "--handoff", handRel, "--tickets", ticketRel+",.trellis/tickets/tr-other1.md")
}

func TestGardenPlanningWorkingDirectory(t *testing.T) {
	installTools(t)
	for _, kind := range []string{"mixed", "explicit", "root", "scoped"} {
		t.Run(kind, func(t *testing.T) {
			g := freshGarden(t)
			g.file("handoff.yaml", gardenHandoff)
			parent := "HND-2026-0042"
			other := strings.ReplaceAll(gardenTicket, "tr-demo01", "tr-other1")
			g.file(ticketRel, other)
			g.file(handDir+"tr-demo01.md", strings.Replace(gardenTicket, "dependencies: []", "dependencies:\n  - target_id: tr-other1\n    type: blocks", 1))
			sub := gardenCLI{t, filepath.Join(g.root, ".trellis/tickets")}
			switch kind {
			case "mixed":
				sub.cmd(2, "verify-gate", "decision-coverage", "--handoff", "../../handoff.yaml", "--tickets", ".,"+parent)
			case "explicit":
				sub.cmd(2, "verify-gate", "decision-coverage", "--handoff", "../../handoff.yaml", "--tickets", "tr-demo01.md,"+parent+"/tr-demo01.md")
			case "root":
				sub.cmd(1, "verify-gate", "decision-coverage", "--handoff", "../../handoff.yaml", "--tickets", ".")
			case "scoped":
				g.file(handDir+"tr-other1.md", other)
				sub.cmd(0, "verify-gate", "decision-coverage", "--handoff", "../../handoff.yaml", "--tickets", ".")
			}
		})
	}
}

func TestGardenPlanningRedirectedRoot(t *testing.T) {
	installTools(t)
	for _, kind := range []string{"tier3", "decision-coverage"} {
		t.Run(kind, func(t *testing.T) {
			g := freshGarden(t)
			const handoff = ".trellis/tmp/handoff.yaml"
			g.file(handoff, gardenHandoff)
			g.file(handDir+"tr-demo01.md", strings.Replace(gardenTicket, "dependencies: []", "dependencies:\n  - target_id: tr-other1\n    type: blocks", 1))
			external := t.TempDir()
			member := "tr-demo01.md"
			if kind == "decision-coverage" {
				external = filepath.Join(external, "tickets")
				member = "HND-2026-0042/tr-demo01.md"
			}
			testFile(t, filepath.Join(external, member), gardenTicket)
			link := handDir + "archive"
			if err := os.Symlink(external, filepath.Join(g.root, link)); err != nil {
				t.Fatal(err)
			}
			if kind == "tier3" {
				g.cmd(2, "verify-gate", kind, "--handoff", handoff, "--ticket", link+"/"+member)
			} else {
				g.cmd(2, "verify-gate", kind, "--handoff", handoff, "--tickets", link)
			}
		})
	}
}
