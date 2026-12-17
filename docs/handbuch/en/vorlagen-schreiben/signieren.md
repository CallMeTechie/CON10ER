---
title: Signing catalogs
summary: Sign a catalog with ed25519 – create a key, sign, verify. For the official catalog and your own catalogs.
order: 20
runtimes: [docker]
related: [vorlagen-schreiben/format, app-vorlagen/eigene-kataloge, app-vorlagen/katalog]
open_in: /apps
open_in_label: Apps
keywords: [sign, signature, ed25519, key, sign-catalog, manifest, public key, private key]
updated: 0.4.0
questions: How do I sign our catalog?
---

The signature proves that the templates come from you and are unchanged. `MANIFEST` lists the SHA-256 of every file of the catalog, `MANIFEST.sig` holds the ed25519 signature of `MANIFEST`. CON10ER checks both: one file more, less or different, and the catalog counts as invalid.

## Create a key {#schluessel}

The CON10ER repository contains `scripts/sign-catalog` (needs Go):

```
scripts/sign-catalog keygen ~/.config/con10er/catalog.key
```

The script writes the **private key** (PKCS#8, readable by you only) and shows the **public key** `ed25519:…`. It never stores the private key in the repository; keep it safe (password manager, hardware token, CI secret). `openssl genpkey -algorithm ed25519` creates a suitable key as well.

## Sign and verify {#signieren}

```
scripts/sign-catalog sign -key ~/.config/con10er/catalog.key -dir path/to/catalog
scripts/sign-catalog verify -dir path/to/catalog -pub ed25519:…
```

Instead of `-key` the environment variable `CON10ER_CATALOG_KEY` may hold the PEM text, for example in CI. After every change to a file you sign again and commit `MANIFEST` and `MANIFEST.sig` with it.

## Enter it in CON10ER {#eintragen}

For your own catalog you enter the public key at the catalog under **Apps › Catalogs**. From then on CON10ER only accepts it signed. The official catalog is signed with the key of the CON10ER project; its public keys are in the code (`internal/appcatalog/keys.go`).
