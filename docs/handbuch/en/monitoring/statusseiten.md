---
title: Status pages
summary: A public, read-only page shows your customers selected services with the availability of the last 90 days and updates – without login and without internal details.
order: 40
related: [monitoring/uptime, domains/projekt]
open_in: /monitoring/status-pages
open_in_label: Monitoring › Status pages
keywords: [status page, status, public, customers, availability, outage, update, subscribe, atom, feed]
updated: 0.4.0
---

A **status page** shows your customers whether your services run. It is public, needs no login and is read only.

## Create {#anlegen}

Under **Monitoring › Status pages** you create a page: title, subtitle and the uptime checks it shows. Every service gets a **public name** and optionally a text, e.g. "Case portal – akten.kanzlei-weber.de". Optionally the page belongs to a project (stack).

## What is public {#oeffentlich}

The page only shows:

- the public names and texts you entered,
- the current state (operational, degraded, outage) and the availability of the last 90 days as bars,
- updates about incidents of the last 90 days with time and duration.

Targets, addresses, error messages, hosts and the name of your tenant never appear. Expired or expiring certificates stay internal.

## Address {#adresse}

CON10ER creates the address itself: `https://<your-con10er>/status/<name>-<random>`. The random part has 16 characters, nobody can guess it. Pages switched off or deleted are unreachable at once. **Open** in the list shows the page with a preview note.

You can already enter an **own domain** (e.g. `status.kanzlei-weber.de`); it is served with the own ingress (CON10ER Edge) or through GateControl.

## Subscribe to updates {#abonnieren}

**Subscribe to updates** delivers the updates as an Atom feed (`/status/<name>/feed.atom`) that any feed reader and many chat programs read.
