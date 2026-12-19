---
title: Glossary
summary: The most important terms around containers, stacks, backups and security – explained briefly.
order: 10
related: [erste-schritte/ueberblick]
keywords: [glossary, terms, explanation, what is, meaning]
updated: 0.7.2
---

Short explanations of the terms you meet in CON10ER and in this handbook.

## Agent {#agent}

A small CON10ER program that runs on another server and connects it to CON10ER. It opens the connection itself; no port has to be open on the server.

## Audit log {#audit-log}

Log of all actions with person, time and result. A hash chain shows whether entries were changed afterwards.

## Backup target {#backup-ziel}

Place where CON10ER stores backups, such as an SFTP server, an S3 bucket or a directory. Technically a restic repository.

## Bind mount {#bind-mount}

A directory or file of the host that is mounted into a container, such as `./config:/config`.

## Compose {#compose}

Docker Compose describes applications made of several containers in one file, the `compose.yaml`. CON10ER uses Compose for stacks.

## Container {#container}

A running program with everything it needs, isolated from the rest of the system. Created from an image.

## CVE {#cve}

Unique number of a known security hole, such as `CVE-2024-3094`. Vulnerability scans report findings with their CVE.

## CVSS {#cvss}

Rating of the severity of a vulnerability from 0 to 10 (Common Vulnerability Scoring System). It determines the severity of a finding, e.g. “High” from 7.0. More in [How a vulnerability scan works](hb:schwachstellen/funktionsweise#schweregrad).

## Deploy {#deploy}

Rolling out a stack: CON10ER writes the files to the host and starts or updates the containers. Every deploy results in a revision.

## Service {#dienst}

An entry under `services:` in the `compose.yaml`, such as `web` or `db`. Every service becomes one or more containers.

## Service account {#dienstkonto}

An account for programs only, for example for scripts or AI assistants. It signs in with API tokens, not with a password.

## Draft {#entwurf}

The editable version of a stack. Changes to the draft only take effect with the next deploy.

## Fingerprint {#fingerprint}

Short checksum of a key or certificate. If you compare it with the provider's details, you know you are talking to the right server.

## Approval {#freigabe}

A person's consent to a plan of the AI assistant. Only then does CON10ER carry out the change.

## GateControl {#gatecontrol}

The public entrance of your services. GateControl accepts requests from the internet, gets the certificates and forwards them through the gateway of the host to the container. Optional; see [Connecting GateControl](hb:gatecontrol/anbinden).

## Gateway {#gateway}

Small container `con10er-gateway` on a host. It takes requests from GateControl and passes them on to the services in the project network. The mode decides how GateControl reaches it: tunnel, direct or local. See [Gateway per host](hb:gatecontrol/gateway).

## Healthcheck {#healthcheck}

A test with which a container regularly reports whether the application inside is healthy.

## Host {#host}

A server with Docker (or Podman) that CON10ER manages. Also called environment in the interface.

## HTTP-01 {#http-01}

Method of Let’s Encrypt to check that a domain is yours: it fetches a check address over port 80. GateControl gets one certificate per hostname this way.

## Image {#image}

The template containers are created from, such as `nginx:1.27`. Images live in registries.

## Integration token {#integrations-token}

Token from GateControl with the permission “CON10ER integration”. CON10ER connects to GateControl with it; it binds itself to exactly one installation.

## known_hosts {#known-hosts}

List of servers whose fingerprint you confirmed. It protects against a foreign server posing as your target.

## Conflict {#konflikt}

A hostname or TCP port that exists in GateControl already, for example as a manual route. CON10ER then does not create the route and shows the conflict. See [Problems and conflicts](hb:gatecontrol/probleme#konflikt).

## MCP {#mcp}

Model Context Protocol: an open standard through which AI clients such as Claude Code use tools of programs like CON10ER.

## mTLS {#mtls}

TLS where both sides identify themselves with certificates. In direct mode GateControl and the gateway talk this way.

## Kill switch {#not-aus}

Locks the AI assistant immediately, on all paths: chat, MCP and API.

## OIDC {#oidc}

OpenID Connect: a standard for single sign-on. Users sign in with a central provider such as Keycloak or Entra ID.

## Passkey {#passkey}

Sign-in without a password using a fingerprint, your face or a security key, following the WebAuthn standard.

## Registry {#registry}

A server that provides images, such as Docker Hub or `ghcr.io`.

## restic {#restic}

The backup program CON10ER uses. It encrypts, deduplicates and stores snapshots.

## Revision {#revision}

Saved state of a stack at a deploy. You can roll back to an earlier revision.

## Role {#rolle}

A set of permissions, such as Operator or Viewer. Role bindings grant roles for all hosts or single environments.

## Route login {#routen-login}

Login of GateControl in front of a page. In CON10ER you switch it on per route; you set the login method in GateControl.

## SBOM {#sbom}

Bill of materials of an image (software bill of materials): every package it contains with its version. A vulnerability scan creates it and matches it against known vulnerabilities, see [How a vulnerability scan works](hb:schwachstellen/funktionsweise#inventar).

## Secret {#secret}

A secret value such as a password, stored encrypted and passed as a variable on deploy.

## SFTP {#sftp}

File transfer over SSH. CON10ER uses it to write backups encrypted to another server.

## Snapshot {#snapshot}

A state of a backup at a point in time. Every snapshot can be restored on its own.

## Stack {#stack}

An application made of one or more containers, described in a `compose.yaml`.

## Token {#token}

A long secret key programs sign in with. CON10ER tokens start with `c10t_`.

## TOTP {#totp}

Six-digit one-time codes from an authenticator app, used as a second factor.

## Tunnel {#tunnel}

Mode of the gateway for home servers without a public IPv4: the gateway builds a WireGuard tunnel to GateControl itself, without port forwarding. See [Home servers without a fixed IP](hb:gatecontrol/heimserver).

## Volume {#volume}

Storage for data that Docker manages. It survives when a container is recreated.

## Maintenance window {#wartungsfenster}

Period in which approved plans of the AI assistant may run, such as Sunday nights.

## Webhook {#webhook}

A call with which one service informs another about an event, such as GitHub telling CON10ER about a push.
