---
title: What is a stack?
summary: A stack is an application made of several containers, described in a compose.yaml. CON10ER starts, updates and stops them together.
order: 10
runtimes: [docker, podman, swarm]
related: [stacks/stack-anlegen, stacks/volumes-und-bind-mounts, git/stacks-aus-git, glossar/begriffe#dienst]
open_in: /stacks
open_in_label: Stacks
keywords: [compose, docker compose, application, project, service]
updated: 0.2.0
questions: How do I turn my docker run into a stack? | Create a stack for Nextcloud for me
---

A stack is an application made of several containers, for example an online shop with a web server, a program and a database. You describe everything in a single file, the **compose.yaml**. CON10ER then starts, updates and stops the containers together.

## How it fits together {#zusammenhang}

![One file describes the stack. Each service becomes one or more containers on the host. Data lives in volumes and survives a restart.](stack-en.svg)

## Why stacks? {#warum}

- **Everything in one place:** ports, variables and volumes are in one file.
- **Repeatable:** the same file runs the same way on every host.
- **Undo:** every deploy is a revision, you can roll back.

## Create your first stack {#anlegen}

1. Open **Stacks** and choose **New stack**. [Open in CON10ER: Stacks](app:/stacks)
2. Enter a name and pick the host the stack should run on.
3. Paste your **compose.yaml** or start with the example below.
4. Click **Check & deploy**. CON10ER shows you what will happen first.

> [!TIP]
> You don't have to write YAML: in the **Graphical** tab you add services with a few clicks. CON10ER writes the file for you.

```yaml compose.yaml · smallest example
services:
  web:
    image: nginx:1.27-alpine
    ports: ["8080:80"]
```

> [!WARNING]
> Your data lives in **volumes**. When you delete a stack they are kept, unless you explicitly tick “Also remove named volumes”. Make a backup first.
