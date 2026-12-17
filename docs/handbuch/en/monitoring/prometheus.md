---
title: Prometheus export
summary: Optionally CON10ER offers the current values in the Prometheus format at /metrics – protected by a token, without shipping a Prometheus.
order: 50
related: [monitoring/ueberblick]
open_in: /monitoring
open_in_label: Monitoring
keywords: [prometheus, metrics, export, grafana, scrape, token]
updated: 0.4.0
---

If you already run a Prometheus, you can collect the values of CON10ER there. The export is **off** by default.

## Enable {#einschalten}

A platform administrator opens **Monitoring › Prometheus export** and switches the export on. CON10ER creates a token and shows it **once**; only its hash is stored. **Issue a new token** makes the old one invalid.

## Scrape configuration {#scrape}

```
scrape_configs:
  - job_name: con10er
    scheme: https
    authorization:
      credentials: <TOKEN>
    static_configs:
      - targets: ['con10er.example.de']
```

Without a valid token `/metrics` answers 401, with the export off 404.

## Metrics {#metriken}

All values describe the last minute; every line carries the tenant as label `tenant`:

- `con10er_host_cpu_percent`, `con10er_host_memory_used_bytes`, `con10er_host_memory_total_bytes`, `con10er_host_disk_used_bytes`, `con10er_host_disk_total_bytes`, `con10er_host_network_receive_bytes_per_second`, `con10er_host_network_transmit_bytes_per_second`
- `con10er_container_cpu_percent`, `con10er_container_memory_used_bytes`, `con10er_container_memory_limit_bytes`, `con10er_container_network_*`, `con10er_container_restarts_last_hour`
- `con10er_uptime_up`, `con10er_uptime_latency_milliseconds`, `con10er_uptime_tls_expiry_days`
- `con10er_alerts_firing`
