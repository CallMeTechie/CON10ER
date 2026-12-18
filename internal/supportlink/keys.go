package supportlink

// DefaultVendorKeys are the shop's public keys built into the server
// (comma-separated "ed25519:<base64>"). Installations verify every
// vendor token with them themselves, so a relay alone can never let anyone
// in. CON10ER_SUPPORT_VENDOR_KEYS replaces them. The release owner fills
// this in with the public key from "con10er-relay keygen"; while it is
// empty, Fernsupport needs CON10ER_SUPPORT_VENDOR_KEYS.
const DefaultVendorKeys = "ed25519:ai618HLfQLo130fqAWaYeGUNuyPzdLTxM58mYYgDpfA="
