---
title: Prometheus-Export
summary: Optional bietet CON10ER die aktuellen Werte im Prometheus-Format unter /metrics an – geschützt mit einem Token, ohne einen Prometheus mitzuliefern.
order: 50
related: [monitoring/ueberblick]
open_in: /monitoring
open_in_label: Monitoring
keywords: [prometheus, metrics, export, grafana, scrape, token]
updated: 0.4.0
---

Wer schon einen Prometheus betreibt, kann die Werte von CON10ER dort sammeln. Der Export ist standardmäßig **aus**.

## Einschalten {#einschalten}

Ein Plattform-Admin öffnet **Monitoring › Prometheus-Export** und schaltet den Export ein. CON10ER erzeugt dabei einen Token und zeigt ihn **einmal** an; gespeichert wird nur sein Hash. **Neuen Token erzeugen** macht den alten ungültig.

## Scrape-Konfiguration {#scrape}

```
scrape_configs:
  - job_name: con10er
    scheme: https
    authorization:
      credentials: <TOKEN>
    static_configs:
      - targets: ['con10er.example.de']
```

Ohne gültigen Token antwortet `/metrics` mit 401, ist der Export aus mit 404.

## Metriken {#metriken}

Alle Werte beschreiben die letzte Minute; jede Zeile trägt den Mandanten als Label `tenant`:

- `con10er_host_cpu_percent`, `con10er_host_memory_used_bytes`, `con10er_host_memory_total_bytes`, `con10er_host_disk_used_bytes`, `con10er_host_disk_total_bytes`, `con10er_host_network_receive_bytes_per_second`, `con10er_host_network_transmit_bytes_per_second`
- `con10er_container_cpu_percent`, `con10er_container_memory_used_bytes`, `con10er_container_memory_limit_bytes`, `con10er_container_network_*`, `con10er_container_restarts_last_hour`
- `con10er_uptime_up`, `con10er_uptime_latency_milliseconds`, `con10er_uptime_tls_expiry_days`
- `con10er_alerts_firing`
