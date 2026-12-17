---
title: Alert rules
summary: Alert rules report through your notification channels when a value stays above or below a threshold for too long – with a resolution message, quiet hours and escalation.
order: 30
related: [monitoring/uptime, betrieb/benachrichtigungen, lizenz/editionen]
open_in: /monitoring/alerts
open_in_label: Monitoring › Alert rules
keywords: [alert, alert rule, threshold, escalation, quiet hours, on call, notification, sms, push, e-mail, acknowledge, test alert]
updated: 0.4.0
---

An **alert rule** watches a metric of hosts or containers or the result of uptime checks. If the value stays above (or below) the **threshold** for longer than the **duration**, the rule fires and reports through the [notification channels](hb:betrieb/benachrichtigungen) of your tenant. When everything is normal again, a **Resolved** message goes to the same channels.

## Condition {#bedingung}

| Metric | Value |
|---|---|
| CPU, memory, disk usage (host) | percent |
| Disk full in (host) | days until the disk is full, from the trend of the last 24 h |
| Network (host) | Mbit/s in and out |
| CPU (container) | percent of one CPU |
| Memory of the limit (container) | percent of the memory limit (only with a limit) |
| Restarts (container) | restarts in the last hour |
| Uptime: unreachable | every probe fails |
| Uptime: response time | milliseconds |
| TLS expiry | days until expiry |

The **duration** prevents alerts on short peaks: with "CPU > 85 % for 5 min" the rule only fires when the CPU was above 85 % for five minutes. **Applies to** limits the rule to certain hosts, stacks or checks; empty means all of the tenant.

## Escalation {#eskalation}

The first step goes to a channel at once. Further steps follow after some time if the alert still fires, for example:

1. immediately: e-mail to the technicians,
2. after 15 min: push to the person on call,
3. after 30 min: SMS channel "On call".

As soon as someone **acknowledges** the incident, the further steps are skipped.

## Quiet hours {#ruhezeiten}

During quiet hours (e.g. Mon–Fri 22:00–06:00 and at the weekend) CON10ER only collects alerts. If an alert still fires when the quiet hours end, it is reported then; alerts that came and went during the quiet hours are summarised in one message. With **report outages anyway**, alerts of uptime checks go out at once even at night. The times apply in the time zone of the CON10ER server.

## Community and Pro {#pro}

Simple alert rules with one step exist in every edition. **Escalation** (more than one step) and **quiet hours** are Pro functions (licence value `monitoring_alerts`). If the licence lapses, your rules are kept and keep reporting through the first step – only quiet hours and further steps rest.

## Test alert {#test}

**Send test alert** sends a test message to every channel of the escalation. That way you check whether e-mail, push or chat arrive without waiting for a real outage. At the bottom of the form you see how often the rule fired in the last 30 days.
