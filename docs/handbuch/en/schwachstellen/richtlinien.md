---
title: Scan policies
summary: Decide per stack, label or as the default whether deploys with critical holes are only shown, warned about or blocked.
order: 20
runtimes: [docker]
related: [schwachstellen/ausnahmen, schwachstellen/scans, hosts/labels, stacks/deploy-und-rollback]
open_in: /scans?tab=policies
open_in_label: Vulnerabilities › Policies
keywords: [scan policy, policy, block, warn, block deploy, override, critical with fix]
updated: 0.9.0
questions: How do I prevent deploys with critical vulnerabilities? | Who may override a block?
---

A **scan policy** decides on deploy what happens with vulnerabilities. It applies to the interface, the API, the AI assistant, Git webhooks and auto-deploy alike.

## Actions {#aktionen}

For every class of findings you choose an action:

- **Show only:** the deploy runs, the findings are listed in the dialog.
- **Warn:** the deploy runs, but with a clear warning in the dialog and in the log.
- **Block:** the deploy is refused.

The classes are **Critical with fix**, **Critical without fix** and **High with fix** from a number of findings you set.

## Scope {#geltung}

A policy applies to a **stack**, to hosts with a **label** (such as `env=prod`) or as the **default** for all others. The most specific one wins: stack before label before default.

[Open in CON10ER: Vulnerabilities › Policies](app:/scans?tab=policies)

## On deploy {#beim-deploy}

In the **Check & deploy** dialog CON10ER shows whether all images have a current scan result and whether the policy is met. If the last result is older than the configured time, CON10ER scans again first.

If there is a newer tag or state of an image, CON10ER suggests it: **Use tag** or **Pull on deploy**.

## Override a block {#uebergehen}

Whoever has the permission `scan:override` can override a block with a **reason**, for example for an urgent hotfix. The reason goes into the audit log. For single known findings an [exception](hb:schwachstellen/ausnahmen) is the better way.

## Configuration and secrets (scanner modules) {#module}

If the tenant has the [configuration check](hb:schwachstellen/konfiguration) or the [secret scan](hb:schwachstellen/secret-scan), CON10ER also checks the content being deployed and applies the same policy:

- **Rules of the configuration check:** per rule **show only**, **warn** or **block**. Without a setting of your own the rule's default applies (e.g. the Docker socket blocks, a missing healthcheck warns).
- **Secrets in compose.yaml and .env:** one action for all findings (default: warn).
- **Do not deploy without a check:** if a quota is used up, deploys otherwise go on with the note "not checked". With this switch the policy blocks instead.

You override a block by the modules like any other – with a reason in the audit log.

