---
title: Monitoring at a glance
summary: CON10ER records CPU, memory, disk, network and restarts of every host and container – in its own database, without an extra service – and shows the history up to one year back.
order: 10
related: [monitoring/uptime, monitoring/alarmregeln, monitoring/prometheus]
open_in: /monitoring
open_in_label: Monitoring
keywords: [monitoring, history, cpu, memory, ram, disk, network, restarts, oom, load, slow, top consumers, ranking]
updated: 0.4.0
---

Under **Monitoring** you see how busy your hosts and containers were over time. CON10ER samples every reachable host once a minute: through the agent, through the Docker API and directly for its own server. You need no Prometheus and no further container.

## History of a host {#verlauf}

The **Hosts** tab shows four charts for the chosen host:

- **CPU:** usage of the host in percent, with average and peak including its time.
- **RAM:** used memory relative to the total memory.
- **Disk:** usage of the file system the agent measures, and the trend per day.
- **Network:** incoming and outgoing traffic in Mbit/s.

At the top right you choose the range: **1 h**, **24 h**, **30 days** or **1 year**. If an alert rule applies to the host, the chart shows its threshold as a dashed line.

Below is the **container ranking**: all containers of the host, sorted by their average CPU in the range, with memory, network and restarts. It usually answers "Why is the host slow?" at a glance.

## History of a container {#container}

In the detail view of a container the **History** tab shows CPU, memory, network and the restarts of the container from 1 hour to 1 year. A memory limit appears as a dashed line. **Events** lists restarts with their reason – for example when the kernel ended the container for lack of memory (OOM) – and alerts that fired for the container.

CON10ER recognises a restart from the events of the container engine. A container re-created by a deploy does not count as a restart. The history belongs to the name of the container and therefore survives deploys.

## Storage and space {#speicher}

The history lives in the CON10ER database (SQLite or PostgreSQL) and is compacted by age:

| Resolution | Kept |
|---|---|
| 1 minute | 48 hours |
| 15 minutes | 30 days |
| 1 hour | 1 year |

The job **monitoring_rollup** compacts and cleans up once an hour (listed under **Schedules & jobs › Jobs**). Per host and per container the database holds at most about 14,500 values at a time, each a compact row of integers. Measured, a host with 20 containers needs in the steady state (one year of history) **about 18 MB with SQLite** and **about 75 MB with PostgreSQL**, i.e. about 0.9 MB or 3.5 MB per host or container. It does not grow beyond that because older data is deleted. Restarts and other events are kept one year.

## Tenants {#mandanten}

The history belongs to the tenant of its host. If a host moves to another tenant, the new tenant also sees the previous history. Every tenant creates its own uptime checks, alert rules, incidents and status pages.

## Permissions {#rechte}

- The history of a host needs `environment:read` for the host; containers and the ranking additionally need `container:read`.
- Seeing uptime checks, alert rules, incidents and status pages needs `monitoring:read`.
- Creating, changing, deleting and acknowledging incidents needs `monitoring:manage`.
- A platform administrator switches on the Prometheus export (`settings:manage`).

## Assistant {#assistent}

The AI assistant knows the tool **monitoring_query**: ask it "Why is the host kw-app-01 slow?" and it reads the history and the top consumers and names the cause. It creates uptime checks and alert rules through **uptime_*** and **alert_rule_*** as a plan you approve. Everything is also available through MCP and the REST API.

## Troubleshooting {#fehlersuche}

- **No values:** CON10ER only samples hosts that are reachable. An agent must be connected, a Docker TCP connection reachable. The first values appear after one or two minutes.
- **No network for the host:** older agents (before 0.4.0) do not report the network traffic of the host. Update the agent.
- **Disk looks wrong:** the agent measures the file system of its path (`CON10ER_DISK_PATH`, default `/`); the server measures its data directory.
