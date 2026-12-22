---
title: Install an app
summary: Fill in the form, read the preview, install – secrets, volumes, domain and backup policy of an app installation.
order: 20
runtimes: [docker]
related: [app-vorlagen/katalog, app-vorlagen/aktualisieren, stacks/secrets-und-variablen, domains/projekt, backups/richtlinien]
open_in: /apps
open_in_label: Apps
keywords: [install app, installation, form, secrets, generate password, volumes, bind mount, domain, backup policy, four eyes, draft]
updated: 0.4.0
questions: Where do I find the admin password after the installation? | Can I create an app as a draft first?
---

A click on a tile opens the form. It comes from the **parameters of the template**; on the right the **preview** shows live what CON10ER would create.

## Basics {#grunddaten}

**Stack name** is the name of the Compose project (lower-case letters, digits, `-` and `_`). **Host** lists the Docker and Podman hosts on which you may create stacks. **Version** is the version of the app the template pins.

## Values and resources {#werte}

**Values** holds the settings of the app, for example time zone, admin user or an optional **host port**. Left empty, CON10ER does not publish the port – which is right when you reach the app through a domain. **Resources** sets limits for RAM and CPU of single services.

The values become variables in the stack's `.env`, in single quotes. Compose takes them literally: a value cannot change `compose.yaml`. CON10ER refuses line breaks and single quotes.

## Generated secrets {#geheimnisse}

CON10ER generates passwords and keys itself (letters and digits, length from the template) and stores them **encrypted under Secrets** of the stack – never in the `.env`. A secret marked “shown once after the installation” (for example the first admin password) is shown **once** right after the installation. Later only people with `stack:secrets.read` see it under the stack's **Secrets**.

## Volumes {#volumes}

Every volume of the template is either a **volume** (managed by Docker) or a **bind mount** (a directory of the host, such as the scanner's consume folder). With **change** you pick an absolute host path instead of the volume. System paths such as `/etc`, `/proc` or the Docker socket are not allowed.

In **CON10ER Cloud** there are only volumes. The form asks neither for folders nor for host ports there.

## Domain {#domain}

The template says which service is public on which port and which services stay internal. CON10ER proposes `<stack>.<zone>` when your tenant has a DNS zone and shows the DNS state. The template proposes the **route login**: apps with their own login and apps for phones (Nextcloud, Vaultwarden) run without. Apps that show their setup to everybody at first, or start with a well-known password (Gitea, WordPress, Immich, BookStack and others), are **always behind the CON10ER sign-in** at first when they have a public domain. Set up your account, then choose **Setup done, open for everyone** or **Keep protected** on the page of the stack. This does not protect a published host port. CON10ER sets up the domain during the installation, exactly as under [Domains per project](hb:domains/projekt). Without a domain the field stays empty.

## Backup {#backup}

When a backup target serves the host, **Create backup policy** creates a policy with a schedule: the whole stack with its volumes, the retention of the template (for example 14 daily, 8 weekly) and hooks such as a database dump via `pg_dump` before the backup. This needs `backup:manage` and `job:manage`.

## Install or draft {#installieren}

**Install** creates the stack and deploys it the normal way: revision 1 is created, the scan policy applies, and so does a **four-eyes rule for deploys** – then the stack is created and the deploy waits under **Approvals**. **Save as draft** only creates the stack; you deploy it yourself later.

## With the assistant {#assistent}

The assistant knows the catalog (`app_catalog_list`, `app_get`), checks an installation beforehand (`app_install_preview`) and proposes it as a plan (`app_install`). You see the preview and approve.
