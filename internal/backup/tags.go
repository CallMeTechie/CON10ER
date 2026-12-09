package backup

import (
	"regexp"
	"strings"
)

// Snapshot tags written by CON10ER. They identify where a snapshot comes
// from; the retention of a policy only touches snapshots with its tag.
const (
	TagCon10er   = "con10er"
	tagPolicy    = "policy:"
	tagEnv       = "env:"
	tagVolume    = "volume:"
	tagStack     = "stack:"
	stackConfDir = "/stack"
)

// PolicyTag marks the snapshots of a backup policy.
func PolicyTag(id string) string { return tagPolicy + id }

// EnvTag marks the environment a snapshot was taken on.
func EnvTag(id string) string { return tagEnv + id }

// VolumeTag names a volume contained in a snapshot.
func VolumeTag(name string) string { return tagVolume + name }

// StackTag names a stack whose compose file is contained in a snapshot.
func StackTag(name string) string { return tagStack + name }

var volumeNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,254}$`)

// ValidVolumeName reports whether name is a valid Docker volume name.
func ValidVolumeName(name string) bool { return volumeNameRe.MatchString(name) }

// VolumePath is where a volume is mounted and stored in snapshots.
func VolumePath(name string) string { return DataDir + "/" + name }

// StackConfigPath is where a stack's compose file is stored in snapshots.
func StackConfigPath(stack string) string { return stackConfDir + "/" + stack + "/compose.yaml" }

// TagInfo is what CON10ER's tags say about a snapshot.
type TagInfo struct {
	PolicyID      string
	EnvironmentID string
	Volumes       []string
	Stacks        []string
}

// ParseTags reads CON10ER's tags; other tags are ignored.
func ParseTags(tags []string) TagInfo {
	var t TagInfo
	for _, tag := range tags {
		switch {
		case strings.HasPrefix(tag, tagPolicy):
			t.PolicyID = strings.TrimPrefix(tag, tagPolicy)
		case strings.HasPrefix(tag, tagEnv):
			t.EnvironmentID = strings.TrimPrefix(tag, tagEnv)
		case strings.HasPrefix(tag, tagVolume):
			t.Volumes = append(t.Volumes, strings.TrimPrefix(tag, tagVolume))
		case strings.HasPrefix(tag, tagStack):
			t.Stacks = append(t.Stacks, strings.TrimPrefix(tag, tagStack))
		}
	}
	return t
}
