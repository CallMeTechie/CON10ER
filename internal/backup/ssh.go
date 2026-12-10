package backup

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/callmetechie/con10er/internal/restic"
)

// SSH keys and host keys of SFTP targets. The private key is kept
// unencrypted (but sealed with the server's secret key) because ssh runs
// non-interactively in the helper container; a pasted key with a
// passphrase is decrypted once when it is saved.

// HostKey is a public host key of an SSH server.
type HostKey struct {
	// Type is the key algorithm, e.g. ssh-ed25519.
	Type string
	// Key is the key in authorized_keys form without comment ("type base64").
	Key string
	// Fingerprint is the SHA256 fingerprint as ssh prints it ("SHA256:…").
	Fingerprint string
}

// GenerateSSHKey creates an ed25519 key pair. It returns the private key in
// OpenSSH PEM form and the public key as an authorized_keys line with
// comment.
func GenerateSSHKey(comment string) (private, public string, err error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	block, err := ssh.MarshalPrivateKey(priv, comment)
	if err != nil {
		return "", "", err
	}
	private = string(pem.EncodeToMemory(block))
	public, err = PublicSSHKey(private, comment)
	return private, public, err
}

// NormalizeSSHKey parses a pasted private key (OpenSSH or PEM form,
// optionally protected by passphrase) and returns it unencrypted in OpenSSH
// form together with its public key.
func NormalizeSSHKey(key, passphrase, comment string) (private, public string, err error) {
	key = strings.TrimSpace(strings.ReplaceAll(key, "\r\n", "\n")) + "\n"
	var raw any
	if passphrase != "" {
		raw, err = ssh.ParseRawPrivateKeyWithPassphrase([]byte(key), []byte(passphrase))
	} else {
		raw, err = ssh.ParseRawPrivateKey([]byte(key))
	}
	var missing *ssh.PassphraseMissingError
	switch {
	case errors.As(err, &missing):
		return "", "", errors.New("der private Schlüssel ist mit einer Passphrase geschützt – bitte die Passphrase angeben")
	case errors.Is(err, x509.IncorrectPasswordError):
		return "", "", errors.New("die Passphrase ist falsch")
	case err != nil:
		return "", "", fmt.Errorf("kein gültiger privater SSH-Schlüssel: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(raw, comment)
	if err != nil {
		return "", "", fmt.Errorf("schlüsseltyp wird nicht unterstützt: %w", err)
	}
	private = string(pem.EncodeToMemory(block))
	public, err = PublicSSHKey(private, comment)
	return private, public, err
}

// PublicSSHKey returns the authorized_keys line of an unencrypted private
// key.
func PublicSSHKey(private, comment string) (string, error) {
	signer, err := ssh.ParsePrivateKey([]byte(private))
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	if comment != "" {
		line += " " + comment
	}
	return line, nil
}

// ParseHostKey parses a host key in authorized_keys or known_hosts form
// (leading host names and trailing comments are ignored).
func ParseHostKey(s string) (HostKey, error) {
	s = strings.TrimSpace(s)
	fields := strings.Fields(s)
	// known_hosts: "host type base64"; authorized_keys: "type base64 [comment]".
	if len(fields) >= 3 && !strings.Contains(fields[0], "ssh-") && !strings.HasPrefix(fields[0], "ecdsa-") &&
		!strings.HasPrefix(fields[0], "sk-") {
		fields = fields[1:]
	}
	if len(fields) < 2 {
		return HostKey{}, errors.New("host-Schlüssel: \"typ base64\" erwartet")
	}
	pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(fields[0] + " " + fields[1]))
	if err != nil {
		return HostKey{}, fmt.Errorf("host-Schlüssel ungültig: %w", err)
	}
	key := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pk)))
	return HostKey{Type: pk.Type(), Key: key, Fingerprint: ssh.FingerprintSHA256(pk)}, nil
}

// hostKeyPreference orders key types; the first one offered is used.
var hostKeyPreference = []string{"ssh-ed25519", "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "ecdsa-sha2-nistp521", "rsa-sha2-512",
	"ssh-rsa"}

// ParseKeyscan reads the output of ssh-keyscan and returns the host keys in
// order of preference (ed25519 first).
func ParseKeyscan(out string) []HostKey {
	var keys []HostKey
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, err := ParseHostKey(line); err == nil {
			keys = append(keys, k)
		}
	}
	rank := func(t string) int {
		for i, p := range hostKeyPreference {
			if p == t {
				return i
			}
		}
		return len(hostKeyPreference)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && rank(keys[j].Type) < rank(keys[j-1].Type); j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}

// SFTPFiles are the key and known_hosts files ssh needs in the helper
// container for repo (none for other kinds or without key).
func SFTPFiles(repo restic.Repository) []File {
	if repo.Kind != restic.KindSFTP || repo.SSHPrivateKey == "" {
		return nil
	}
	return []File{
		{Path: restic.SSHKeyFile, Data: []byte(repo.SSHPrivateKey), Mode: 0o600},
		{Path: restic.SSHKnownHostsFile, Data: []byte(repo.KnownHostsLine()), Mode: 0o644},
	}
}

// SFTPBatchFile is where the sftp batch script is written.
const SFTPBatchFile = "/ssh/batch"

// SFTPProbe is what a connection test found on an SFTP target.
type SFTPProbe struct {
	// TotalBytes, UsedBytes and FreeBytes come from the statvfs extension
	// (0 when the server does not support it).
	TotalBytes, UsedBytes, FreeBytes int64
	HasSpace                         bool
	// PathExists reports whether the repository path exists; Entries is
	// the number of entries in it; Repository whether it holds a restic
	// repository (a "config" file).
	PathExists bool
	Entries    int
	Repository bool
}

// SFTPProbeCommand returns the entrypoint arguments and the batch file of a
// connection test: df for the space and a listing of the repository path.
func SFTPProbeCommand(repo restic.Repository) ([]string, File) {
	args := append([]string{"sftp"}, restic.SSHOptions(restic.SSHKeyFile, restic.SSHKnownHostsFile)...)
	args = append(args, "-b", SFTPBatchFile, "-P", strconv.Itoa(repo.SFTPPort()), repo.SFTPDestination())
	batch := "-df " + repo.Path + "\n-df\n-ls -1a " + repo.Path + "\n"
	return args, File{Path: SFTPBatchFile, Data: []byte(batch), Mode: 0o644}
}

// ParseSFTPProbe reads the output of the batch from SFTPProbeCommand.
func ParseSFTPProbe(out string) SFTPProbe {
	var p SFTPProbe
	section := ""
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if cmd, ok := strings.CutPrefix(line, "sftp> "); ok {
			cmd = strings.TrimPrefix(strings.TrimSpace(cmd), "-")
			switch {
			case strings.HasPrefix(cmd, "df"):
				section = "df"
			case strings.HasPrefix(cmd, "ls"):
				section = "ls"
			default:
				section = ""
			}
			continue
		}
		switch section {
		case "df":
			f := strings.Fields(line)
			if p.HasSpace || len(f) < 3 {
				continue
			}
			size, e1 := strconv.ParseInt(f[0], 10, 64)
			used, e2 := strconv.ParseInt(f[1], 10, 64)
			avail, e3 := strconv.ParseInt(f[2], 10, 64)
			if e1 == nil && e2 == nil && e3 == nil {
				p.TotalBytes, p.UsedBytes, p.FreeBytes, p.HasSpace = size*1024, used*1024, avail*1024, true
			}
		case "ls":
			if line == "" || strings.Contains(line, "not found") || strings.HasPrefix(line, "Can't") || strings.HasPrefix(line, "Couldn't") {
				continue
			}
			p.PathExists = true
			name := line[strings.LastIndex(line, "/")+1:]
			switch name {
			case ".", "..":
			case "config":
				p.Repository = true
				p.Entries++
			default:
				p.Entries++
			}
		}
	}
	return p
}

// IsHostKeyMismatch reports whether ssh output says that the server's host
// key differs from the pinned one.
func IsHostKeyMismatch(out string) bool {
	return strings.Contains(out, "REMOTE HOST IDENTIFICATION HAS CHANGED") || strings.Contains(out, "Host key verification failed")
}

// ParseDf reads "df -kP <path>" output and returns total, used and free
// bytes.
func ParseDf(out string) (total, used, free int64, ok bool) {
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 4 || f[0] == "Filesystem" {
			continue
		}
		t, e1 := strconv.ParseInt(f[1], 10, 64)
		u, e2 := strconv.ParseInt(f[2], 10, 64)
		a, e3 := strconv.ParseInt(f[3], 10, 64)
		if e1 == nil && e2 == nil && e3 == nil {
			return t * 1024, u * 1024, a * 1024, true
		}
	}
	return 0, 0, 0, false
}
