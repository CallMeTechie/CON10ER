package appcatalog

import "crypto/ed25519"

// OfficialKeys are the public keys the official catalog is signed with
// (catalog/MANIFEST.sig). Only public keys belong into the code; the
// private key stays with the maintainers (scripts/sign-catalog, see
// docs/app-vorlagen.md). A new key is added here before catalogs are
// signed with it; old keys stay until no supported release needs them.
var OfficialKeys = []string{
	"ed25519:VnHNi9kHW184z4Si8EovfH/x2Ni6YF+sRufrmWRoHbg=", // 028c256f66ffb75d
}

// Official returns the parsed official keys.
func Official() []ed25519.PublicKey {
	out := make([]ed25519.PublicKey, 0, len(OfficialKeys))
	for _, k := range OfficialKeys {
		if pub, err := ParsePublicKey(k); err == nil {
			out = append(out, pub)
		}
	}
	return out
}
