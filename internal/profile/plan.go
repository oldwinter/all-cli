package profile

import (
	"context"
	"fmt"

	"github.com/oldwinter/all-cli/internal/execx"
	"github.com/oldwinter/all-cli/internal/tools/argocd"
	"github.com/oldwinter/all-cli/internal/tools/docker"
	"github.com/oldwinter/all-cli/internal/tools/gh"
	"github.com/oldwinter/all-cli/internal/tools/glab"
	"github.com/oldwinter/all-cli/internal/tools/kargo"
	"github.com/oldwinter/all-cli/internal/tools/kubectl"
)

// StepStatus records the lifecycle state of a single profile switch step.
type StepStatus string

const (
	StepStatusPlanned StepStatus = "planned"
	StepStatusApplied StepStatus = "applied"
	StepStatusFailed  StepStatus = "failed"
)

// Step describes one tool transition in a profile plan or execution result.
type Step struct {
	Tool    string            `json:"tool"`
	Action  string            `json:"action"`
	Target  map[string]string `json:"target"`
	Command []string          `json:"command"`
	Status  StepStatus        `json:"status"`
	Error   string            `json:"error,omitempty"`
}

// RunSummary aggregates step outcomes for a dry-run or live profile switch.
type RunSummary struct {
	Total   int `json:"total"`
	Planned int `json:"planned"`
	Applied int `json:"applied"`
	Failed  int `json:"failed"`
}

// RunResult is the structured result of `all-cli profile use`.
type RunResult struct {
	ConfigPath string     `json:"config_path,omitempty"`
	Profile    string     `json:"profile"`
	DryRun     bool       `json:"dry_run"`
	OK         bool       `json:"ok"`
	Summary    RunSummary `json:"summary"`
	Steps      []Step     `json:"steps"`
}

// BuildPlan produces the ordered list of switch steps for a profile without
// invoking any external tool.
func BuildPlan(p Profile) []Step {
	steps := make([]Step, 0, len(CanonicalToolOrder))
	if p.Kubectl != nil {
		steps = append(steps, buildKubectlStep(p.Kubectl))
	}
	if p.Docker != nil {
		steps = append(steps, Step{
			Tool:    "docker",
			Action:  "use_context",
			Target:  map[string]string{"context": p.Docker.Context},
			Command: []string{"all-cli", "docker", "use", p.Docker.Context},
			Status:  StepStatusPlanned,
		})
	}
	if p.GH != nil {
		steps = append(steps, Step{
			Tool:    "gh",
			Action:  "use_account",
			Target:  map[string]string{"hostname": p.GH.Hostname, "user": p.GH.User},
			Command: []string{"all-cli", "gh", "use", "--hostname", p.GH.Hostname, "--user", p.GH.User},
			Status:  StepStatusPlanned,
		})
	}
	if p.GLab != nil {
		steps = append(steps, Step{
			Tool:    "glab",
			Action:  "use_host",
			Target:  map[string]string{"host": p.GLab.Host},
			Command: []string{"all-cli", "glab", "use", p.GLab.Host},
			Status:  StepStatusPlanned,
		})
	}
	if p.ArgoCD != nil {
		steps = append(steps, Step{
			Tool:    "argocd",
			Action:  "use_context",
			Target:  map[string]string{"context": p.ArgoCD.Context},
			Command: []string{"all-cli", "argocd", "use", p.ArgoCD.Context},
			Status:  StepStatusPlanned,
		})
	}
	if p.Kargo != nil {
		steps = append(steps, buildKargoStep(p.Kargo))
	}
	return steps
}

func buildKubectlStep(target *KubectlTarget) Step {
	if target.Context != "" {
		cmd := []string{"all-cli", "kubectl", "use", target.Context}
		fields := map[string]string{"context": target.Context}
		if target.Namespace != "" {
			cmd = append(cmd, "--namespace", target.Namespace)
			fields["namespace"] = target.Namespace
		}
		return Step{
			Tool:    "kubectl",
			Action:  "use_context",
			Target:  fields,
			Command: cmd,
			Status:  StepStatusPlanned,
		}
	}
	return Step{
		Tool:    "kubectl",
		Action:  "set_namespace",
		Target:  map[string]string{"namespace": target.Namespace},
		Command: []string{"all-cli", "kubectl", "namespace", target.Namespace},
		Status:  StepStatusPlanned,
	}
}

func buildKargoStep(target *KargoTarget) Step {
	if target.Unset {
		return Step{
			Tool:    "kargo",
			Action:  "unset_project",
			Target:  map[string]string{"unset": "true"},
			Command: []string{"all-cli", "kargo", "use", "--unset"},
			Status:  StepStatusPlanned,
		}
	}
	return Step{
		Tool:    "kargo",
		Action:  "set_project",
		Target:  map[string]string{"project": target.Project},
		Command: []string{"all-cli", "kargo", "use", target.Project},
		Status:  StepStatusPlanned,
	}
}

// DryRun returns a RunResult describing the steps that Apply would execute.
func DryRun(configPath, profileName string, p Profile) RunResult {
	steps := BuildPlan(p)
	return RunResult{
		ConfigPath: configPath,
		Profile:    profileName,
		DryRun:     true,
		OK:         true,
		Summary: RunSummary{
			Total:   len(steps),
			Planned: len(steps),
		},
		Steps: steps,
	}
}

// Apply executes each planned step in canonical tool order using the existing
// tool adapters backed by runner, collecting per-step outcomes. If ctx is
// cancelled before a step starts, Apply aborts early without running remaining
// steps.
func Apply(ctx context.Context, runner execx.Runner, configPath, profileName string, p Profile) RunResult {
	if ctx == nil {
		ctx = context.Background()
	}
	steps := BuildPlan(p)
	summary := RunSummary{Total: len(steps)}

	for i := range steps {
		if err := ctx.Err(); err != nil {
			for j := i; j < len(steps); j++ {
				steps[j].Status = StepStatusFailed
				steps[j].Error = fmt.Sprintf("aborted: %v", err)
				summary.Failed++
			}
			break
		}
		err := executeStep(ctx, runner, p, steps[i].Tool)
		if err != nil {
			steps[i].Status = StepStatusFailed
			steps[i].Error = err.Error()
			summary.Failed++
			continue
		}
		steps[i].Status = StepStatusApplied
		summary.Applied++
	}

	return RunResult{
		ConfigPath: configPath,
		Profile:    profileName,
		DryRun:     false,
		OK:         summary.Failed == 0,
		Summary:    summary,
		Steps:      steps,
	}
}

func executeStep(ctx context.Context, runner execx.Runner, p Profile, toolID string) error {
	switch toolID {
	case "kubectl":
		return applyKubectl(ctx, runner, p.Kubectl)
	case "docker":
		return docker.New(runner).UseContext(ctx, p.Docker.Context)
	case "gh":
		return gh.New(runner).UseAccount(ctx, p.GH.Hostname, p.GH.User)
	case "glab":
		_, err := glab.New(runner).UseHost(ctx, p.GLab.Host)
		return err
	case "argocd":
		return argocd.New(runner).UseContext(ctx, p.ArgoCD.Context)
	case "kargo":
		return applyKargo(ctx, runner, p.Kargo)
	default:
		return fmt.Errorf("unsupported profile tool %q", toolID)
	}
}

func applyKubectl(ctx context.Context, runner execx.Runner, target *KubectlTarget) error {
	adapter := kubectl.New(runner)
	if target.Context != "" {
		if err := adapter.UseContext(ctx, target.Context); err != nil {
			return err
		}
		if target.Namespace != "" {
			if err := adapter.SetNamespaceForContext(ctx, target.Context, target.Namespace); err != nil {
				return fmt.Errorf("switched kubectl context to %q, but setting namespace %q failed: %w", target.Context, target.Namespace, err)
			}
		}
		return nil
	}
	return adapter.SetNamespaceForCurrentContext(ctx, target.Namespace)
}

func applyKargo(ctx context.Context, runner execx.Runner, target *KargoTarget) error {
	adapter := kargo.New(runner)
	if target.Unset {
		return adapter.SetDefaultProject(ctx, "")
	}
	return adapter.SetDefaultProject(ctx, target.Project)
}
