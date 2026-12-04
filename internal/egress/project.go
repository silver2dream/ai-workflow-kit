package egress

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/silver2dream/ai-workflow-kit/internal/config"
	"github.com/silver2dream/ai-workflow-kit/internal/repo"
)

// ProjectSpec fills a dispatch's spec from the project at root: what its
// configuration adds, the toolchains of its repos, and the hosts of the Go
// modules their go.sum files already name. It reads the project's own copy on the host, never
// an agent's worktree, so what an agent adds to a go.sum does not widen
// what it may reach.
func ProjectSpec(root string, cfg *config.Config, s Spec) Spec {
	// What the project's configuration adds (guardrails.egress): package
	// sources of its own, and hosts its Go modules may come from.
	for _, host := range cfg.Guardrails.Egress.Sources {
		if !slices.Contains(s.Sources, host) {
			s.Sources = append(s.Sources, host)
		}
	}
	for _, host := range cfg.Guardrails.Egress.ModuleHosts {
		if !slices.Contains(s.ModuleHosts, host) {
			s.ModuleHosts = append(s.ModuleHosts, host)
		}
	}
	for _, r := range cfg.Repos {
		toolchain := repo.ToolchainOf(r.Language)
		if toolchain == "" {
			continue
		}
		if !slices.Contains(s.Toolchains, toolchain) {
			s.Toolchains = append(s.Toolchains, toolchain)
		}
		if toolchain != repo.ToolchainGo {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(r.Path), "go.sum"))
		if err != nil {
			continue
		}
		for _, host := range ModuleHostsOf(data) {
			if !slices.Contains(s.ModuleHosts, host) {
				s.ModuleHosts = append(s.ModuleHosts, host)
			}
		}
	}
	return s
}
