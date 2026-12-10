package backup

import (
	"path"
	"regexp"
	"strconv"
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
	tagBind      = "bind:"
	tagDatabase  = "db:"
	tagSchema    = "schema:"
	tagReason    = "reason:"
	tagUpdateTo  = "update-to:"
	stackConfDir = "/stack"
	bindDir      = "/bind"
)

// BindTag names a stack whose bind mounts are contained in a snapshot.
func BindTag(stack string) string { return tagBind + stack }

// DatabaseTag marks a snapshot of CON10ER's own database (sqlite or
// postgres).
func DatabaseTag(driver string) string { return tagDatabase + driver }

// SchemaTag is the schema version of a database snapshot.
func SchemaTag(v int64) string { return tagSchema + strconv.FormatInt(v, 10) }

// ReasonTag says why a database snapshot was made (schedule, manual,
// update).
func ReasonTag(r string) string { return tagReason + r }

// UpdateToTag is the version an update went to (reason update).
func UpdateToTag(v string) string { return tagUpdateTo + v }

// BindPath is where a bind mount is mounted and stored in snapshots:
// /bind/<stack>/<path relative to the stack directory>, or
// /bind/<stack>/host/<absolute path> outside of it.
func BindPath(stack, source, workingDir string) string {
	if workingDir != "" {
		if rest, ok := strings.CutPrefix(source, strings.TrimSuffix(workingDir, "/")+"/"); ok && rest != "" {
			return path.Join(bindDir, stack, rest)
		}
	}
	return path.Join(bindDir, stack, "host", source)
}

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
	// Binds are stacks with bind mounts in the snapshot.
	Binds []string
	// Database is sqlite or postgres for a snapshot of CON10ER's database.
	Database string
	Schema   int64
	Reason   string
	UpdateTo string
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
		case strings.HasPrefix(tag, tagBind):
			t.Binds = append(t.Binds, strings.TrimPrefix(tag, tagBind))
		case strings.HasPrefix(tag, tagDatabase):
			t.Database = strings.TrimPrefix(tag, tagDatabase)
		case strings.HasPrefix(tag, tagSchema):
			t.Schema, _ = strconv.ParseInt(strings.TrimPrefix(tag, tagSchema), 10, 64)
		case strings.HasPrefix(tag, tagReason):
			t.Reason = strings.TrimPrefix(tag, tagReason)
		case strings.HasPrefix(tag, tagUpdateTo):
			t.UpdateTo = strings.TrimPrefix(tag, tagUpdateTo)
		}
	}
	return t
}
