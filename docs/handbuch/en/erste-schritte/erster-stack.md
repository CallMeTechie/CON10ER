---
title: Your first stack
summary: Start a first application as a stack, look at its logs and update it – step by step with a small example.
order: 40
runtimes: [docker]
related: [stacks/was-ist-ein-stack, stacks/stack-anlegen, stacks/deploy-und-rollback, container/logs-und-terminal]
open_in: /stacks
open_in_label: Stacks
keywords: [first stack, example, whoami, nginx, deploy, beginner]
updated: 0.2.0
questions: Which application makes a good first stack? | How do I reach my stack in the browser?
---

The quickest way to understand CON10ER is a small example. We start a web server that shows a test page.

## Create the stack {#anlegen}

1. Open **Stacks** and click **New stack**. [Open in CON10ER: Stacks](app:/stacks)
2. Enter `hello` as the name and pick the host `local`.
3. Replace the content of the editor with the example below.
4. Click **Check & deploy**. CON10ER checks the file, shows you the plan and starts the container.

```yaml compose.yaml
services:
  web:
    image: traefik/whoami:latest
    ports:
      - "8081:80"
    restart: unless-stopped
```

Then open `http://<server>:8081`. You see a page with details about the container.

## Look at the logs {#logs}

In the stack, click the service `web` and then **Logs**. You see every request live. That is also how you find errors in your applications later.

## Change and roll back {#aendern}

Change the port to `"8082:80"` and deploy again. CON10ER creates a new **revision** for it. If you don't like the result, go back with one click under **Revisions**, see [Deploy and rollback](hb:stacks/deploy-und-rollback).

> [!TIP]
> Instead of writing YAML you can click services, ports and volumes together in the **Graphical** tab. CON10ER writes the `compose.yaml` for you.

## Clean up {#aufraeumen}

When you no longer need the test stack, choose **Delete stack …** and tick **Take it down first**. Then the containers on the host disappear as well.
