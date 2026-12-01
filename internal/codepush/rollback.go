package codepush

import (
	"context"
	"errors"
	"fmt"

	"github.com/bitrise-io/bitrise-plugins-codepush-cli/internal/bitrise"
	"github.com/bitrise-io/bitrise-plugins-codepush-cli/internal/output"
)

// Rollback executes the rollback workflow: validate, resolve deployment,
// optionally resolve target label to update ID, call API, wait until processed, export summary.
func Rollback(ctx context.Context, client Client, opts *RollbackOptions, out *output.Writer) (*RollbackResult, error) {
	if err := validateRollbackOptions(opts); err != nil {
		return nil, err
	}

	deploymentID, err := ResolveDeployment(ctx, client, opts.AppID, opts.DeploymentID, out)
	if err != nil {
		return nil, err
	}

	req := RollbackRequest{}

	if opts.TargetLabel != "" {
		updateID, err := resolveUpdateLabel(ctx, client, deploymentID, opts.TargetLabel, out)
		if err != nil {
			return nil, err
		}
		req.PackageID = updateID
	}

	step := out.StartStep("Rolling back deployment")
	pkg, err := client.Rollback(ctx, deploymentID, req)
	if err != nil {
		step.Cancel()
		return nil, fmt.Errorf("rollback failed: %w", err)
	}
	step.Done()

	pkg, err = waitForCopy(ctx, client, pkg.ID, DefaultPollConfig, out)
	if err != nil {
		return nil, err
	}

	result := &RollbackResult{
		UpdateID:     pkg.ID,
		AppID:        opts.AppID,
		DeploymentID: deploymentID,
		Label:        pkg.UpdateVersion,
		AppVersion:   pkg.AppVersion,
	}

	if bitrise.IsBitriseEnvironment() {
		exportSummary("codepush-rollback-summary.json", result, out)
	}

	return result, nil
}

func validateRollbackOptions(opts *RollbackOptions) error {
	if err := validateBaseOptions(opts.AppID, opts.Token); err != nil {
		return err
	}
	if opts.DeploymentID == "" {
		return errors.New("deployment is required: set --deployment or CODEPUSH_DEPLOYMENT")
	}
	return nil
}

// updateLister is the subset of Client needed by resolveUpdateLabel.
type updateLister interface {
	ListUpdates(ctx context.Context, deploymentID string) ([]Update, error)
}

// resolveUpdateLabel finds an update by its label (e.g. "v3") or update ID within a deployment.
func resolveUpdateLabel(ctx context.Context, client updateLister, deploymentID, label string, out *output.Writer) (string, error) {
	step := out.StartStep("Resolving release label %q", label)
	updates, err := client.ListUpdates(ctx, deploymentID)
	if err != nil {
		step.Cancel()
		return "", fmt.Errorf("listing updates: %w", err)
	}

	for _, u := range updates {
		if u.UpdateVersion == label || u.ID == label {
			step.Done()
			out.Info("Resolved to %s", u.ID)
			return u.ID, nil
		}
	}

	step.Cancel()
	return "", fmt.Errorf("release label %q not found in deployment: check the label or omit --target-release to rollback to the previous release", label)
}

// waitForCopy waits until a promoted or rolled-back copy is processed, then
// reads it back for its update_version.
func waitForCopy(ctx context.Context, client Client, updateID string, cfg PollConfig, out *output.Writer) (*Update, error) {
	err := out.Indeterminate("Processing update", func() error {
		_, pollErr := pollStatus(ctx, client, updateID, cfg)
		return pollErr
	})
	if err != nil {
		return nil, fmt.Errorf("update %s was created, but waiting for it failed: %w", updateID, err)
	}

	pkg, err := client.GetUpdate(ctx, updateID)
	if err != nil {
		return nil, fmt.Errorf("update %s was processed, but reading it back failed: %w", updateID, err)
	}
	return pkg, nil
}
