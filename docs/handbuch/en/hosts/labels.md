---
title: Location and labels
summary: Organise hosts with a location and labels. Labels filter lists and decide where scan policies, registry credentials and maintenance windows apply.
order: 70
runtimes: [docker]
related: [schwachstellen/richtlinien, schwachstellen/registries, assistent/regeln]
open_in: /hosts
open_in_label: Hosts
keywords: [label, labels, location, tag, filter, env=prod, group]
updated: 0.2.0
---

Once you have several hosts, order helps. Every host can have a **location** and any number of **labels**.

## Add labels {#labels}

1. Open **Hosts** and choose **Edit** on the host.
2. Enter a location, for example `Falkenstein` or `Basement`.
3. Add labels: as `key=value` such as `env=prod`, or as a free tag such as `nas`. Enter or comma adds a label.
4. Save.

Letters, digits and a few special characters are allowed. There is a maximum number of labels per host, which CON10ER shows while you type.

## Where labels apply {#wirkung}

- **Filters** on the Hosts page and, if you like, in the sidebar.
- **Scan policies:** a policy for `env=prod` applies to all hosts with this label, see [Scan policies](hb:schwachstellen/richtlinien).
- **Registry credentials** can be limited to hosts with certain labels.
- **Maintenance windows** of the AI assistant apply to hosts with matching labels.

> [!TIP]
> Agree on a few keys early, such as `env=prod|staging|dev` and `team=…`. Then filters and policies stay clear.
