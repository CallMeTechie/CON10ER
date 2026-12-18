---
title: Jobs and schedules
summary: Recurring tasks such as backups, scans, updates and clean-up run as jobs – right away or on a schedule.
order: 70
related: [backups/richtlinien, schwachstellen/scans, schwachstellen/image-updates, container/images#aufraeumen]
open_in: /schedules
open_in_label: Schedules
keywords: [schedule, cron, job, recurring, nightly, automatic, jobs, queue]
updated: 0.2.0
---

CON10ER does longer-running work as a **job** in the background. Jobs survive a server restart and are retried on errors.

## Job types {#typen}

| Type | What it does |
|---|---|
| Backup | backs up a backup policy |
| Vulnerability scan | scans an image or all images of a host |
| Image update check | asks registries for newer states |
| Stack auto-update | deploys a stack with fresh images when there are updates |
| Git sync | syncs a stack with Git, optionally with deploy |
| Clean-up | removes unused images, networks and volumes |
| Command in container | runs a command in a running container |

## Create a schedule {#anlegen}

1. Open **Schedules** and create a schedule. [Open in CON10ER: Schedules](app:/schedules)
2. Choose the type, host and target of the job.
3. Enter the time as a cron expression, for example `30 2 * * *` for daily at 02:30, or as `@daily`.
4. Choose the time zone. CON10ER shows you the next runs to check.

If the server was off at the time, the schedule runs once after the start.

## Follow jobs {#jobs}

Under **Schedules & jobs › Jobs** you see running and finished jobs with their log. Waiting jobs can be cancelled. Finished jobs are deleted after `CON10ER_JOB_RETENTION_DAYS`.
