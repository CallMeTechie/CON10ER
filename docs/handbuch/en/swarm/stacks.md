---
title: Stacks on a swarm
summary: Roll out, update and remove a compose file on a swarm with docker stack deploy.
order: 20
runtimes: [swarm]
related: [swarm/services, hosts/swarm, stacks/was-ist-ein-stack]
open_in: /swarm/stacks
open_in_label: Stacks
keywords: [stack, docker stack deploy, docker stack rm, compose, deploy, replicas, update_config, placement, prune, swarm stack]
updated: 0.2.0
questions: How do I deploy a stack to a swarm? | How do swarm stacks differ from compose stacks?
---

A **stack** on a swarm is a compose file that describes several services, networks, configs and secrets together. CON10ER rolls it out with `docker stack deploy`, exactly like on the command line. Each service is then called `<stack>_<service>`, for example `web_api`.

## Difference to compose stacks {#unterschied}

On Docker and Podman hosts, CON10ER starts stacks with `docker compose` on one machine. On a swarm, `docker stack deploy` spreads the services over all nodes. That is why a few rules apply:

- Images have to come from a registry; the swarm ignores `build:`.
- What the swarm should plan goes under `deploy:`: `replicas`, `mode: global`, `update_config`, `resources` and `placement`.
- Bind mounts point to the path on the node a task happens to run on. For data, better use volumes or configs.
- Networks are automatically overlay networks across all nodes.

## Deploy a stack {#deployen}

1. Open **Stacks** and click **New stack**. [Open in CON10ER: Stacks](app:/swarm/stacks)
2. Enter a **name**: lower case letters, digits, `-` and `_`.
3. Write or paste the **compose file**. CON10ER offers a small template.
4. Under **Variables (.env)** you can add lines such as `API_TAG=3.2.1`. In the file you then write `${API_TAG}`.
5. Click **Deploy**. Below, you see the output of `docker stack deploy`.

```yaml docker-stack.yml
services:
  api:
    image: ghcr.io/acme/web-api:${API_TAG}
    deploy:
      replicas: 3
      update_config:
        parallelism: 1
        delay: 10s
        failure_action: rollback
      resources:
        reservations:
          cpus: "0.5"
          memory: 512M
```

The button **Deploy stack** on the Services page leads here as well. The deploy passes registry credentials from CON10ER on to the nodes.

> [!TIP]
> Passwords do not belong in the variables but in [secrets](hb:swarm/configs-und-secrets). CON10ER stores variables together with the compose file.

## Change a stack {#aendern}

Click a stack in the list. The editor shows the compose file you last deployed from CON10ER. Change it and click **Deploy** again. The swarm only updates the services that changed, according to their update settings.

If **Remove services that are no longer in the file** is ticked, the deploy deletes services you took out of the file (`--prune`).

In the column **Deployed**, CON10ER counts up the revision and shows who deployed when. Stacks someone deployed outside CON10ER show as “external”. CON10ER does not know their file. Paste it once and deploy, then you manage the stack here from now on.

## Remove a stack {#entfernen}

The trash can in the list runs `docker stack rm`. That removes all services, networks, configs and secrets of the stack. Volumes stay on the nodes.

## Permissions and requirements {#rechte}

Deploying and removing need the permission `stack:deploy`, looking needs `swarm:read`. The docker CLI has to be present on the server. It is included in the server image; otherwise set its path with `CON10ER_DOCKER_CLI`.
