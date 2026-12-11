---
title: Applying manifests
summary: Bring YAML manifests into the cluster, check them first with a dry run in the cluster and see the changes as a diff.
order: 20
runtimes: [kubernetes]
related: [kubernetes/workloads, hosts/kubernetes]
open_in: /kubernetes/workloads
open_in_label: Workloads
keywords: [kubernetes, manifest, yaml, kubectl apply, server-side apply, dry run, diff, rollout, field manager]
updated: 0.2.0
questions: How do I apply a Kubernetes manifest? | What does the dry run do?
---

With **Apply manifest** you bring YAML into the cluster, just like `kubectl apply`. You see beforehand what changes, and CON10ER checks everything in the cluster before anything is stored.

## How to apply a manifest {#anwenden}

1. Open **Workloads** and pick the namespace at the top. [Open in CON10ER: Workloads](app:/kubernetes/workloads)
2. Paste your YAML on the right under **Apply manifest** or click **Load file**. Separate several objects with `---`.
3. Click **Check (dry run)**. CON10ER then shows the **Diff**.
4. Read the list of objects: **new**, **changed** or **unchanged**.
5. Keep **Wait for the rollout and show the status** on if you want to see whether the new pods come up.
6. Click **Apply 2 objects** (the number depends on your manifest).

Objects without `metadata.namespace` go to the chosen namespace. If **All** is chosen at the top, CON10ER takes the namespace of the selected workload.

## What the dry run checks {#dry-run}

The dry run runs in the cluster itself (server-side). The API server checks the schema, the admission rules and the permissions of the service account, but stores nothing. If CON10ER shows "Dry run ok · schema and permissions checked", applying will most likely work.

If the dry run fails, the message of the cluster appears below, for example a typo in a field name or a missing permission.

## Reading the diff {#diff}

The diff compares the object as it is in the cluster now with the result of the dry run. Red lines with `-` go away, green ones with `+` are added. For new objects everything is green. CON10ER hides fields the cluster maintains itself (status, timestamps, versions).

## Waiting for the rollout {#rollout}

With **Wait for the rollout** CON10ER waits up to two minutes after applying until Deployments, StatefulSets and DaemonSets have rolled out. Then every object shows "rolled out" or how far it got. If a rollout hangs, look at the pods of the workload on the same page.

## Who owns the fields? {#feldverwalter}

CON10ER uses **server-side apply** with the field manager `con10er`. Kubernetes then remembers that the fields from your manifest belong to CON10ER. If a field belonged to someone else before, for example `kubectl`, CON10ER takes it over (like `kubectl apply --server-side --force-conflicts`).

> [!WARNING]
> If another tool maintains the same objects, such as Argo CD or Flux, it may reset your change. Better change such objects where they come from.

## With the assistant {#assistent}

The AI assistant can read workloads, pods, logs, services and nodes, and can propose changes with the tools `k8s_restart_workload`, `k8s_scale_workload` and `k8s_apply_manifest`. Changes always run as a plan that people approve. For a manifest the assistant runs a dry run first, and the plan shows the diff.

Applied manifests, restarts and scaling appear in the **audit log**.
