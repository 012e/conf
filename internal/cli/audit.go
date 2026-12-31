package cli

import "github.com/spf13/cobra"

const (
	// MutatingAnnotation marks Cobra commands that modify system or config state.
	MutatingAnnotation = "conf/mutating"
	// SkipAuditAnnotation marks Cobra commands (and their subtrees) that must never be audit-logged.
	SkipAuditAnnotation = "conf/skip-audit"

	annotationTrue = "true"
)

// MarkMutating marks cmd as a state-mutating command for audit logging.
func MarkMutating(cmd *cobra.Command) *cobra.Command {
	if cmd == nil {
		return nil
	}
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[MutatingAnnotation] = annotationTrue
	return cmd
}

// MarkSkipAudit marks cmd (and its descendants) as excluded from audit logging.
func MarkSkipAudit(cmd *cobra.Command) *cobra.Command {
	if cmd == nil {
		return nil
	}
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[SkipAuditAnnotation] = annotationTrue
	return cmd
}

// IsMutatingCommand reports whether cmd is statically marked as mutating.
func IsMutatingCommand(cmd *cobra.Command) bool {
	if cmd == nil {
		return false
	}
	return cmd.Annotations[MutatingAnnotation] == annotationTrue
}

// ShouldSkipAudit reports whether cmd or any of its ancestors should be excluded from audit logging.
func ShouldSkipAudit(cmd *cobra.Command) bool {
	if cmd == nil {
		return false
	}
	root := cmd.Root()
	for c := cmd; c != nil; c = c.Parent() {
		if c.Annotations[SkipAuditAnnotation] == annotationTrue {
			return true
		}
		if c.Parent() == root {
			switch c.Name() {
			case "help", "completion", cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd:
				return true
			}
		}
		if c == root {
			break
		}
	}
	return false
}
