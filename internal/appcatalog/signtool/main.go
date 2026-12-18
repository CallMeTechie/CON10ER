// Command signtool signs the app catalog (scripts/sign-catalog calls it).
//
//	signtool keygen <private-key-file>   new key pair (the private key never belongs into the repository)
//	signtool sign -key <file> [-dir catalog]
//	signtool manifest [-dir catalog]      rewrite MANIFEST only (no key; the old MANIFEST.sig no longer fits)
//	signtool verify [-dir catalog] [-pub ed25519:…]
//	signtool bundle [-dir catalog] -out <file>   JSON bundle for CON10ER_APP_CATALOG_URL
//
// The private key is a PKCS#8 PEM file (also what "openssl genpkey
// -algorithm ed25519" writes); instead of -key the environment variable
// CON10ER_CATALOG_KEY may hold the PEM text (e.g. in a CI secret).
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/callmetechie/con10er/internal/appcatalog"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "keygen":
		err = keygen(os.Args[2:])
	case "sign":
		err = sign(os.Args[2:])
	case "manifest":
		err = manifest(os.Args[2:])
	case "verify":
		err = verify(os.Args[2:])
	case "bundle":
		err = bundle(os.Args[2:])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Fehler:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: sign-catalog keygen <file> | sign -key <file> [-dir catalog] | manifest [-dir catalog] | verify [-dir catalog] [-pub key] | bundle -out <file>")
	os.Exit(2)
}

// insideRepo reports whether p lies in the Git work tree of the current directory.
func insideRepo(p string) bool {
	abs, err := filepath.Abs(p)
	if err != nil {
		return true
	}
	dir, _ := os.Getwd()
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			rel, err := filepath.Rel(d, abs)
			return err == nil && !strings.HasPrefix(rel, "..")
		}
		if filepath.Dir(d) == d {
			return false
		}
	}
}

func keygen(args []string) error {
	if len(args) != 1 {
		return errors.New("keygen <private-key-file>")
	}
	out := args[0]
	if insideRepo(out) {
		return errors.New("der private Schlüssel gehört nicht ins Repository – wähle einen Pfad außerhalb (z. B. ~/.config/con10er/catalog.key)")
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // path given by the maintainer
	if err != nil {
		return err
	}
	if err := pem.Encode(f, &pem.Block{Type: "PRIVATE KEY", Bytes: der}); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Printf("Privater Schlüssel: %s (geheim halten, sicher aufbewahren)\n", out)
	fmt.Printf("Öffentlicher Schlüssel: %s\n", appcatalog.FormatPublicKey(pub))
	fmt.Printf("Schlüssel-ID: %s\n", appcatalog.KeyID(pub))
	fmt.Println("Den öffentlichen Schlüssel in internal/appcatalog/keys.go (OfficialKeys) eintragen, dann signieren.")
	return nil
}

func loadKey(file string) (ed25519.PrivateKey, error) {
	var raw []byte
	if file != "" {
		b, err := os.ReadFile(file) //nolint:gosec // path given by the maintainer
		if err != nil {
			return nil, err
		}
		raw = b
	} else if env := os.Getenv("CON10ER_CATALOG_KEY"); env != "" {
		raw = []byte(env)
	} else {
		return nil, errors.New("-key <Datei> oder CON10ER_CATALOG_KEY angeben")
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("kein PEM-Schlüssel")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	priv, ok := k.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("kein ed25519-Schlüssel")
	}
	return priv, nil
}

func sign(args []string) error {
	fs := flag.NewFlagSet("sign", flag.ExitOnError)
	key := fs.String("key", "", "private key (PKCS#8 PEM)")
	dir := fs.String("dir", "catalog", "catalog directory")
	_ = fs.Parse(args)
	priv, err := loadKey(*key)
	if err != nil {
		return err
	}
	files, err := appcatalog.ReadFS(os.DirFS(*dir), ".")
	if err != nil {
		return err
	}
	delete(files, appcatalog.ManifestFile)
	delete(files, appcatalog.SignatureFile)
	pub, _ := priv.Public().(ed25519.PublicKey)
	if _, err := appcatalog.Load(files, appcatalog.Options{}); err != nil {
		return err
	}
	manifest := appcatalog.BuildManifest(files)
	if err := os.WriteFile(filepath.Join(*dir, appcatalog.ManifestFile), manifest, 0o644); err != nil { //nolint:gosec // public file
		return err
	}
	if err := os.WriteFile(filepath.Join(*dir, appcatalog.SignatureFile), appcatalog.Sign(priv, manifest), 0o644); err != nil { //nolint:gosec // public file
		return err
	}
	fmt.Printf("%d Dateien signiert mit Schlüssel %s\n", len(files), appcatalog.KeyID(pub))
	return nil
}

// manifest rewrites MANIFEST without signing, for changes prepared by
// someone without the key: the hashes can be reviewed, the maintainer signs
// later with sign (which writes MANIFEST again).
func manifest(args []string) error {
	fs := flag.NewFlagSet("manifest", flag.ExitOnError)
	dir := fs.String("dir", "catalog", "catalog directory")
	_ = fs.Parse(args)
	files, err := appcatalog.ReadFS(os.DirFS(*dir), ".")
	if err != nil {
		return err
	}
	delete(files, appcatalog.ManifestFile)
	delete(files, appcatalog.SignatureFile)
	c, err := appcatalog.Load(files, appcatalog.Options{})
	if err != nil {
		return err
	}
	for _, p := range c.Problems {
		fmt.Println("Problem:", p)
	}
	if len(c.Problems) > 0 {
		return errors.New("der Katalog hat Probleme")
	}
	if err := os.WriteFile(filepath.Join(*dir, appcatalog.ManifestFile), appcatalog.BuildManifest(files), 0o644); err != nil { //nolint:gosec // public file
		return err
	}
	fmt.Printf("MANIFEST mit %d Dateien geschrieben; MANIFEST.sig passt erst nach scripts/sign-catalog sign wieder\n", len(files))
	return nil
}

func verify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ExitOnError)
	dir := fs.String("dir", "catalog", "catalog directory")
	pubFlag := fs.String("pub", "", "public key (default: the official keys)")
	_ = fs.Parse(args)
	keys := appcatalog.Official()
	if *pubFlag != "" {
		k, err := appcatalog.ParsePublicKey(*pubFlag)
		if err != nil {
			return err
		}
		keys = []ed25519.PublicKey{k}
	}
	files, err := appcatalog.ReadFS(os.DirFS(*dir), ".")
	if err != nil {
		return err
	}
	c, err := appcatalog.Load(files, appcatalog.Options{Keys: keys, RequireSignature: true})
	if err != nil {
		return err
	}
	for _, p := range c.Problems {
		fmt.Println("Problem:", p)
	}
	fmt.Printf("%s %s: %d Vorlagen, signiert mit %s\n", c.Name, c.Version, len(c.Apps), c.Verification.KeyID)
	if len(c.Problems) > 0 {
		return errors.New("der Katalog hat Probleme")
	}
	return nil
}

func bundle(args []string) error {
	fs := flag.NewFlagSet("bundle", flag.ExitOnError)
	dir := fs.String("dir", "catalog", "catalog directory")
	out := fs.String("out", "", "output file")
	_ = fs.Parse(args)
	if *out == "" {
		return errors.New("-out fehlt")
	}
	files, err := appcatalog.ReadFS(os.DirFS(*dir), ".")
	if err != nil {
		return err
	}
	b, err := json.Marshal(appcatalog.Bundle{Files: appcatalog.StringFiles(files)})
	if err != nil {
		return err
	}
	return os.WriteFile(*out, b, 0o644) //nolint:gosec // public file
}
