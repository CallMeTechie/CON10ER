# Release-Verifizierung

Jedes Release (Git-Tag `v*`) wird ausschließlich vom Workflow `.github/workflows/release.yml` gebaut und
veröffentlicht. Dabei entstehen:

- Multi-Arch-Images (`linux/amd64`, `linux/arm64`): `ghcr.io/callmetechie/con10er`,
  `ghcr.io/callmetechie/con10er-agent`, `ghcr.io/callmetechie/con10er-relay` und `ghcr.io/callmetechie/con10er-dev-box`
  (App „Dev-Box“ des Katalogs)
- eine **keylose cosign-Signatur** je Image (Sigstore-Bundle; Identität ist der Release-Workflow über GitHub OIDC, es gibt
  keinen langlebigen Signaturschlüssel)
- eine **SBOM** (SPDX, erzeugt mit syft) als signierte cosign-Attestation je Image
- eine **Build-Provenienz** (SLSA) als GitHub-Attestation, auch in der Registry abgelegt – nur solange das
  Repository öffentlich ist (siehe [Build-Provenienz](#build-provenienz))
- Binaries `con10er-server_<version>_linux_<arch>` und `con10er-agent_<version>_linux_<arch>` mit `SHA256SUMS`,
  Signatur-Bundles (`*.sigstore.json`) und, bei öffentlichem Repository, Provenienz
- `install.sh` (Installationsskript), `cloud-host.sh` ([Cloud-Hosts](cloud-hosts.md)) und `compose.yaml` mit
  Signatur-Bundles; ihre Prüfsummen stehen ebenfalls in `SHA256SUMS` (siehe
  [Installationsskript prüfen](#installationsskript-prüfen))

Benötigt werden [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) 3 (geprüft mit 3.1.6) und für
die Provenienz die GitHub CLI (`gh`).

Ab dem ersten Release nach 0.1.0 signiert der Release-Workflow mit cosign 3 im Sigstore-Bundle-Format: Signatur und
SBOM-Attestation hängen als OCI-Referrer am Image, die `*.sigstore.json` der Binaries sind Sigstore-Bundles. Die
Befehle unten gelten dafür ohne weitere Schalter.

**Version 0.1.0** wurde noch mit cosign 2 im bisherigen Format signiert (Tags `sha256-….sig`/`.att` neben dem Image).
cosign 3 findet diese Image-Signaturen und die SBOM nur mit dem zusätzlichen Schalter `--new-bundle-format=false` bei
`cosign verify` und `cosign verify-attestation`, sonst meldet es `no matching signatures exist` bzw. findet für
`--type spdxjson` nur die Provenienz. Die Binaries von 0.1.0 lassen sich ohne Schalter prüfen.

## Images prüfen

```bash
VERSION=0.2.0   # gewünschte Version (0.1.0: siehe Hinweis oben)
IMAGE=ghcr.io/callmetechie/con10er:$VERSION   # bzw. …/con10er-agent:$VERSION

cosign verify "$IMAGE" \
  --certificate-identity "https://github.com/CallMeTechie/CON10ER/.github/workflows/release.yml@refs/tags/v$VERSION" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

Die Identität muss in Groß-/Kleinschreibung genau dem Repository-Namen auf GitHub entsprechen.

Die Ausgabe nennt die geprüften Signaturen; ohne gültige Signatur endet `cosign` mit einem Fehler. Die Identität ist
an den Workflow **und** den Tag gebunden – ein Image, das aus einem anderen Workflow oder Branch stammt, besteht die
Prüfung nicht. Alle Releases auf einmal erlaubt
`--certificate-identity-regexp '^https://github.com/CallMeTechie/CON10ER/\.github/workflows/release\.yml@refs/tags/v'`.

Für den Betrieb den geprüften Digest verwenden, damit später kein anderes Image unter demselben Tag geladen wird:

```bash
docker buildx imagetools inspect "$IMAGE" --format '{{.Manifest.Digest}}'
# image: ghcr.io/callmetechie/con10er@sha256:…
```

## SBOM

```bash
cosign verify-attestation "$IMAGE" --type spdxjson \
  --certificate-identity "https://github.com/CallMeTechie/CON10ER/.github/workflows/release.yml@refs/tags/v$VERSION" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  | jq -r '.payload' | base64 -d | jq '.predicate' > con10er-sbom.spdx.json
```

Die SBOM lässt sich mit eigenen Werkzeugen auswerten, z. B. `grype sbom:con10er-sbom.spdx.json`. Die SPDX-Dateien
liegen außerdem dem GitHub-Release bei.

## Build-Provenienz

```bash
gh attestation verify "oci://$IMAGE" --repo CallMeTechie/con10er
```

Bestätigt, dass das Image aus diesem Repository, aus dem genannten Commit und vom Release-Workflow gebaut wurde.

GitHub speichert Attestations nur für öffentliche Repositories (bei privaten nur mit Organisations-Tarif). Solange
CON10ER privat ist, überspringt der Release-Workflow diesen Schritt; für diese Releases gibt es keine
Build-Provenienz, `gh attestation verify` findet dann nichts. cosign-Signaturen und SBOM sind davon nicht betroffen.

## Binaries prüfen

```bash
VERSION=0.2.0   # gewünschte Version (0.1.0: siehe Hinweis oben)
F=con10er-server_${VERSION}_linux_amd64
gh release download "v$VERSION" --repo CallMeTechie/con10er -p "$F" -p "$F.sigstore.json" -p SHA256SUMS -p SHA256SUMS.sigstore.json

cosign verify-blob "$F" --bundle "$F.sigstore.json" \
  --certificate-identity "https://github.com/CallMeTechie/CON10ER/.github/workflows/release.yml@refs/tags/v$VERSION" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --check --ignore-missing SHA256SUMS
gh attestation verify "$F" --repo CallMeTechie/con10er   # nur bei Releases mit Provenienz
./"$F" -version
```

`-version` zeigt Version, Commit und Build-Datum; sie werden beim Bau per `-ldflags` in
`internal/version` gesetzt und erscheinen auch in `GET /api/v1/system/info` und im Start-Log.

## Installationsskript prüfen

`install.sh` prüft `compose.yaml` selbst gegen `SHA256SUMS` des Releases. Wer zusätzlich das Skript und
`SHA256SUMS` gegen die Signatur des Release-Workflows prüfen will, bevor er es ausführt:

```bash
VERSION=0.4.0
gh release download "v$VERSION" --repo CallMeTechie/con10er -p install.sh -p SHA256SUMS -p SHA256SUMS.sigstore.json
cosign verify-blob SHA256SUMS --bundle SHA256SUMS.sigstore.json \
  --certificate-identity "https://github.com/CallMeTechie/CON10ER/.github/workflows/release.yml@refs/tags/v$VERSION" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --check --ignore-missing SHA256SUMS
sh install.sh --version "v$VERSION"
```

`https://con10er.com/install.sh` leitet auf das Asset `install.sh` des neuesten Releases weiter. `cloud-host.sh` prüfst du
auf dieselbe Weise (`-p cloud-host.sh`).

## Richtlinie in Kubernetes oder Registries

Wer Images vor dem Start automatisch prüfen lassen will (z. B. mit Sigstore policy-controller oder Kyverno), verwendet
dieselbe Identität (`…/release.yml@refs/tags/v*`) und denselben Issuer wie oben.
