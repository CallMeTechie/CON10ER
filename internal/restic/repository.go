package restic

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Kind is the storage backend of a repository.
type Kind string

// Supported backends.
const (
	KindLocal Kind = "local"
	KindSFTP  Kind = "sftp"
	KindS3    Kind = "s3"
	KindB2    Kind = "b2"
	KindREST  Kind = "rest"
)

// Repository describes where a restic repository lives and how to open it.
//
// Which fields are used depends on Kind:
//
//   - local: Path (absolute)
//   - sftp:  User (optional), Host, Port (optional, 22 when 0), Path; optionally
//     SSHPrivateKey (OpenSSH PEM, unencrypted) with HostKey ("type base64"),
//     see SFTPCommand
//   - s3:    Endpoint (http(s) URL), Bucket, Prefix, Region, AccessKeyID, SecretAccessKey
//   - b2:    Bucket, Prefix, AccountID, AccountKey
//   - rest:  RESTURL (http(s) URL, may carry a user name but no password), RESTPassword
//
// Password is the repository password and is needed for every kind. The
// fields named by SecretFields must be stored encrypted.
type Repository struct {
	Kind Kind `json:"kind"`

	Path string `json:"path,omitempty"`
	User string `json:"user,omitempty"`
	Host string `json:"host,omitempty"`
	Port int    `json:"port,omitempty"`

	Endpoint        string `json:"endpoint,omitempty"`
	Bucket          string `json:"bucket,omitempty"`
	Prefix          string `json:"prefix,omitempty"`
	Region          string `json:"region,omitempty"`
	AccessKeyID     string `json:"accessKeyId,omitempty"`
	SecretAccessKey string `json:"secretAccessKey,omitempty"`

	AccountID  string `json:"accountId,omitempty"`
	AccountKey string `json:"accountKey,omitempty"`

	RESTURL      string `json:"restUrl,omitempty"`
	RESTPassword string `json:"restPassword,omitempty"`

	// SSHPrivateKey is the private key for SFTP (secret); SSHPublicKey its
	// public half in authorized_keys form; HostKey the expected host key of
	// the SFTP server ("type base64").
	SSHPrivateKey string `json:"sshPrivateKey,omitempty"`
	SSHPublicKey  string `json:"sshPublicKey,omitempty"`
	HostKey       string `json:"hostKey,omitempty"`

	// QuotaBytes is an optional size limit of the target set by the user
	// (shown as "quota" where the backend reports none).
	QuotaBytes int64 `json:"quotaBytes,omitempty"`

	Password string `json:"password,omitempty"`
}

var (
	sftpUserRe = regexp.MustCompile(`^[A-Za-z0-9._][A-Za-z0-9._-]*$`)
	hostnameRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)
	s3BucketRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{1,253}[A-Za-z0-9]$`)
	b2BucketRe = regexp.MustCompile(`^[A-Za-z0-9-]{6,50}$`)
	regionRe   = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	errControl = errors.New("must not contain control characters")
)

// Validate checks that all fields needed by Kind are present and well formed.
func (r Repository) Validate() error {
	if r.Password == "" {
		return errors.New("repository password is required")
	}
	for name, v := range map[string]string{
		"password": r.Password, "access key id": r.AccessKeyID, "secret access key": r.SecretAccessKey,
		"account id": r.AccountID, "account key": r.AccountKey, "rest password": r.RESTPassword,
	} {
		if hasControl(v) {
			return fmt.Errorf("%s %w", name, errControl)
		}
	}
	switch r.Kind {
	case KindLocal:
		if !strings.HasPrefix(r.Path, "/") {
			return errors.New("local repository path must be absolute")
		}
		return checkPath(r.Path)
	case KindSFTP:
		return r.validateSFTP()
	case KindS3:
		return r.validateS3()
	case KindB2:
		if !b2BucketRe.MatchString(r.Bucket) {
			return errors.New("invalid B2 bucket name")
		}
		if err := checkPrefix(r.Prefix); err != nil {
			return err
		}
		if r.AccountID == "" || r.AccountKey == "" {
			return errors.New("B2 account id and key are required")
		}
		return nil
	case KindREST:
		u, err := r.restURL()
		if err != nil {
			return err
		}
		if _, ok := u.User.Password(); ok {
			return errors.New("REST URL must not contain a password; use the password field")
		}
		return nil
	case "":
		return errors.New("repository kind is required")
	default:
		return fmt.Errorf("unknown repository kind %q", r.Kind)
	}
}

func (r Repository) validateSFTP() error {
	if r.User != "" && !sftpUserRe.MatchString(r.User) {
		return errors.New("invalid SFTP user name")
	}
	if !validHost(r.Host) {
		return errors.New("invalid SFTP host")
	}
	if r.Port < 0 || r.Port > 65535 {
		return errors.New("SFTP port out of range")
	}
	if r.Path == "" {
		return errors.New("SFTP path is required")
	}
	if strings.ContainsAny(r.Path, " \t'\"\\") {
		return errors.New("SFTP path must not contain spaces, quotes or backslashes")
	}
	if r.SSHPrivateKey != "" {
		if hasControlExceptNewline(r.SSHPrivateKey) {
			return errors.New("SSH private key " + errControl.Error())
		}
		if !hostKeyRe.MatchString(r.HostKey) {
			return errors.New("SFTP host key is required with an SSH key")
		}
	}
	return checkPath(r.Path)
}

// hostKeyRe matches a public key in authorized_keys form without comment.
var hostKeyRe = regexp.MustCompile(`^(ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp(256|384|521)|sk-ssh-ed25519@openssh\.com|sk-ecdsa-sha2-nistp256@openssh\.com) [A-Za-z0-9+/]+={0,3}$`)

// SFTP file locations inside the restic container (see SFTPCommand).
const (
	SSHKeyFile        = "/ssh/id"
	SSHKnownHostsFile = "/ssh/known_hosts"
)

// SSHOptions are the ssh options CON10ER uses for SFTP targets: only the
// given key and the pinned host key, never interactive.
func SSHOptions(keyFile, knownHosts string) []string {
	return []string{"-F", "/dev/null", "-i", keyFile, "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile=" + knownHosts, "-o", "GlobalKnownHostsFile=/dev/null",
		"-o", "ConnectTimeout=20", "-o", "ServerAliveInterval=60"}
}

// SFTPPort returns the SSH port of an SFTP repository.
func (r Repository) SFTPPort() int {
	if r.Port == 0 {
		return 22
	}
	return r.Port
}

// SFTPDestination returns user@host (or host) for ssh.
func (r Repository) SFTPDestination() string {
	if r.User == "" {
		return r.Host
	}
	return r.User + "@" + r.Host
}

// KnownHostsLine returns the known_hosts entry pinning HostKey.
func (r Repository) KnownHostsLine() string {
	host := r.Host
	if r.SFTPPort() != 22 {
		host = "[" + r.Host + "]:" + strconv.Itoa(r.SFTPPort())
	}
	return host + " " + r.HostKey + "\n"
}

// SFTPCommand returns the value of restic's sftp.command option for an
// SFTP repository with its own key: ssh with the key in SSHKeyFile and the
// pinned host key in SSHKnownHostsFile. Both files must exist where restic
// runs. It is empty for other repositories. The result contains no secret.
func (r Repository) SFTPCommand() string {
	if r.Kind != KindSFTP || r.SSHPrivateKey == "" {
		return ""
	}
	args := append([]string{"ssh"}, SSHOptions(SSHKeyFile, SSHKnownHostsFile)...)
	args = append(args, "-p", strconv.Itoa(r.SFTPPort()), r.SFTPDestination(), "-s", "sftp")
	return strings.Join(args, " ")
}

func (r Repository) validateS3() error {
	u, err := url.Parse(r.Endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("S3 endpoint must be an http(s) URL")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return errors.New("S3 endpoint must only contain scheme, host and port")
	}
	if !s3BucketRe.MatchString(r.Bucket) {
		return errors.New("invalid S3 bucket name")
	}
	if err := checkPrefix(r.Prefix); err != nil {
		return err
	}
	if r.Region != "" && !regionRe.MatchString(r.Region) {
		return errors.New("invalid S3 region")
	}
	if r.AccessKeyID == "" || r.SecretAccessKey == "" {
		return errors.New("S3 access key id and secret access key are required")
	}
	return nil
}

func (r Repository) restURL() (*url.URL, error) {
	u, err := url.Parse(r.RESTURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("REST URL must be an http(s) URL")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("REST URL must not contain a query or fragment")
	}
	return u, nil
}

// restUser returns the user name embedded in RESTURL.
func (r Repository) restUser() string {
	u, err := url.Parse(r.RESTURL)
	if err != nil || u.User == nil {
		return ""
	}
	return u.User.Username()
}

// URL returns the repository string restic expects (the value of
// RESTIC_REPOSITORY). It never contains a secret: REST credentials are
// passed through the environment instead. The result is only meaningful for
// a repository that passed Validate.
func (r Repository) URL() string {
	switch r.Kind {
	case KindLocal:
		return r.Path
	case KindSFTP:
		user := ""
		if r.User != "" {
			user = r.User + "@"
		}
		ipv6 := strings.Contains(r.Host, ":")
		if (r.Port == 0 || r.Port == 22) && !ipv6 {
			return "sftp:" + user + r.Host + ":" + r.Path
		}
		port := r.Port
		if port == 0 {
			port = 22
		}
		// URL form: an absolute path gives the double slash restic expects.
		return "sftp://" + user + net.JoinHostPort(r.Host, strconv.Itoa(port)) + "/" + r.Path
	case KindS3:
		return "s3:" + strings.TrimRight(r.Endpoint, "/") + "/" + r.Bucket + joinPrefix(r.Prefix, "/")
	case KindB2:
		return "b2:" + r.Bucket + joinPrefix(r.Prefix, ":")
	case KindREST:
		u, err := url.Parse(r.RESTURL)
		if err != nil {
			return ""
		}
		u.User = nil
		return "rest:" + u.String()
	}
	return ""
}

var subNameRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Sub is the repository of the given name below r, with the same access. The
// name is one step of a path: lower case letters, digits and single dashes.
func (r Repository) Sub(name string) (Repository, error) {
	if !subNameRe.MatchString(name) {
		return Repository{}, fmt.Errorf("invalid name of a repository %q", name)
	}
	switch r.Kind {
	case KindLocal, KindSFTP:
		r.Path = strings.TrimRight(r.Path, "/") + "/" + name
	case KindS3, KindB2:
		r.Prefix = strings.TrimLeft(strings.Trim(r.Prefix, "/")+"/"+name, "/")
	case KindREST:
		u, err := r.restURL()
		if err != nil {
			return Repository{}, err
		}
		r.RESTURL = u.JoinPath(url.PathEscape(name)).String()
	}
	return r, nil
}

// Env returns the environment variables restic needs to open the
// repository, including RESTIC_REPOSITORY and RESTIC_PASSWORD.
func (r Repository) Env() []string {
	env := []string{"RESTIC_REPOSITORY=" + r.URL(), "RESTIC_PASSWORD=" + r.Password}
	switch r.Kind {
	case KindS3:
		env = append(env, "AWS_ACCESS_KEY_ID="+r.AccessKeyID, "AWS_SECRET_ACCESS_KEY="+r.SecretAccessKey)
		if r.Region != "" {
			env = append(env, "AWS_DEFAULT_REGION="+r.Region)
		}
	case KindB2:
		env = append(env, "B2_ACCOUNT_ID="+r.AccountID, "B2_ACCOUNT_KEY="+r.AccountKey)
	case KindREST:
		if user := r.restUser(); user != "" || r.RESTPassword != "" {
			env = append(env, "RESTIC_REST_USERNAME="+user, "RESTIC_REST_PASSWORD="+r.RESTPassword)
		}
	}
	return env
}

// SecretFields returns the JSON names of the fields of this repository kind
// that hold secrets and must be stored encrypted.
func (r Repository) SecretFields() []string {
	fields := []string{"password"}
	switch r.Kind {
	case KindS3:
		fields = append(fields, "secretAccessKey")
	case KindB2:
		fields = append(fields, "accountKey")
	case KindREST:
		fields = append(fields, "restPassword")
	case KindSFTP:
		fields = append(fields, "sshPrivateKey")
	}
	return fields
}

// Redactor returns a redactor that hides this repository's secrets.
func (r Repository) Redactor() *Redactor {
	return NewRedactor(r.Secrets()...)
}

// Secrets returns the secret values of the repository (for redaction).
func (r Repository) Secrets() []string {
	return []string{r.Password, r.SecretAccessKey, r.AccountKey, r.RESTPassword, r.SSHPrivateKey}
}

func joinPrefix(prefix, sep string) string {
	prefix = strings.Trim(prefix, "/")
	if prefix == "" {
		return ""
	}
	return sep + prefix
}

func validHost(h string) bool {
	if hostnameRe.MatchString(h) {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil
}

func checkPath(p string) error {
	if hasControl(p) {
		return errors.New("path must not contain control characters")
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return errors.New("path must not contain '..'")
		}
	}
	return nil
}

func checkPrefix(p string) error {
	if strings.ContainsAny(p, " \\:") {
		return errors.New("prefix must not contain spaces, backslashes or colons")
	}
	return checkPath(p)
}

func hasControlExceptNewline(s string) bool {
	for _, c := range s {
		if (c < 0x20 && c != '\n' && c != '\r') || c == 0x7f {
			return true
		}
	}
	return false
}

func hasControl(s string) bool {
	for _, c := range s {
		if c < 0x20 || c == 0x7f {
			return true
		}
	}
	return false
}
