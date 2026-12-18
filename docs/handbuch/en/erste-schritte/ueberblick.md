---
title: What is CON10ER?
summary: CON10ER manages containers, stacks and hosts in one web interface – from the home server to the company. Learn the most important terms here.
order: 10
runtimes: [docker, podman, swarm, kubernetes]
related: [erste-schritte/installation, erste-schritte/erster-stack, stacks/was-ist-ein-stack, glossar/begriffe#container]
open_in: /
open_in_label: Dashboard
keywords: [introduction, overview, start, dashboard, homelab, home server]
updated: 0.2.0
questions: What can CON10ER do? | Where should I start?
---

CON10ER is a web interface for your containers. You see at a glance what runs on your servers, start and stop applications, roll out updates and back up your data. You don't need to memorise any commands.

## The most important terms {#begriffe}

- **Host** (also *environment*): a server with Docker or Podman that CON10ER manages. The server CON10ER itself runs on is there from the start. It is called `local` and marked “this server”. On a home server this is usually your only host, see [This server](hb:hosts/docker).
- **Container:** a running program in its own isolated environment, for example a web server or a database.
- **Image:** the template a container is created from, such as `nginx:1.27`.
- **Stack:** an application made of one or more containers, described in a `compose.yaml`.
- **Volume:** storage for data that survives a restart or update of the container.

You find all terms in the [glossary](hb:glossar/begriffe).

## What CON10ER does for you {#funktionen}

- **Containers and stacks:** create, start, stop, update and roll back.
- **Several hosts** connected under **Hosts → Add host**: through a small agent without open ports, via Docker TCP with TLS or with Podman.
- **Backups** of volumes, bind mounts and its own database with restic.
- **Vulnerabilities:** find them in images and warn about or block unsafe deploys.
- **Users & roles** with roles, a second factor, single sign-on and an audit log.
- **AI assistant** in the chat or over MCP that proposes changes you approve.

## Finding your way {#orientierung}

The navigation is on the left. At the top you find the search (Ctrl+K or ⌘K) for pages, containers, stacks and handbook articles. The **?** key opens the matching help from this handbook on every page.

> [!TIP]
> New here? Read [Installation](hb:erste-schritte/installation), then [First sign-in](hb:erste-schritte/erste-anmeldung), and create [your first stack](hb:erste-schritte/erster-stack). All together it takes less than 15 minutes.
