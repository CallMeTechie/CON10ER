---
title: Networks, configs and secrets
summary: Create overlay networks and manage configs and secrets for services on a swarm. Nobody can show secret values again.
order: 30
runtimes: [swarm]
related: [swarm/stacks, swarm/services, hosts/swarm]
open_in: /swarm/configs
open_in_label: Configs & secrets
keywords: [overlay, network, attachable, encrypted, config, secret, password, /run/secrets, docker secret create, docker config create]
updated: 0.2.0
questions: How do I create a secret on a swarm? | Can I look at the value of a secret? | What do I need an overlay network for?
---

## Overlay networks {#netzwerke}

An **overlay network** connects services across all nodes. Every stack automatically gets its own network `<stack>_default`. You need your own network when services from different stacks should talk to each other.

Under **Networks** you see all swarm networks with their subnet and the services attached. [Open in CON10ER: Networks](app:/swarm/networks) **Create overlay network** creates one:

- **Attachable:** standalone containers that do not belong to a service may join too.
- **Internal:** the network has no outside access.
- **Encrypted:** traffic between the nodes runs over IPsec. This costs some performance.
- **Subnet:** optional, for example `10.20.0.0/24`. Without it, the swarm picks one.

In a stack you use such a network as `external: true`. It can only be removed when no service uses it any more. The network `ingress` belongs to the swarm and cannot be removed.

## Configs {#configs}

A **config** is a file the swarm places into the containers, for example an `nginx.conf`. Configs are not secret and cannot be changed: for a new version you create a new config with a new name.

Under **Configs & secrets**, click **Create config**, enter name and content and save. [Open in CON10ER: Configs & secrets](app:/swarm/configs) The list shows which services use a config.

## Secrets {#secrets}

A **secret** is a confidential value such as a database password. The swarm stores it encrypted and only places it into the containers of the services that use it, under `/run/secrets/<name>`.

1. Click **Create secret**.
2. Enter a name, for example `db_password`, and the value.
3. Save. CON10ER sends the value to the swarm and does not keep it.

> [!WARNING]
> Afterwards nobody can look at the value of a secret, neither in CON10ER nor with the Docker CLI. The audit log only says that the secret was created and how large it is. So keep the value elsewhere, for example in your password manager.

You use the secret in a stack like this:

```yaml docker-stack.yml
services:
  db:
    image: postgres:17-alpine
    environment:
      POSTGRES_PASSWORD_FILE: /run/secrets/db_password
    secrets:
      - db_password
secrets:
  db_password:
    external: true
```

Configs and secrets can only be removed when no service uses them any more. Creating and removing need the permission `swarm:manage`.
