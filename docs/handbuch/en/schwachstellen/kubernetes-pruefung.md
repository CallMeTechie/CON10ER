---
title: Kubernetes check
summary: Checks Kubernetes clusters read-only – RBAC, pod security, NetworkPolicies, requests/limits, images and secrets – with the reason and the fix for every finding.
order: 65
runtimes: [kubernetes]
related: [schwachstellen/scanner-module, kubernetes/manifeste, kubernetes/workloads, schwachstellen/ausnahmen]
open_in: /scans?tab=kubernetes
open_in_label: Vulnerabilities › Kubernetes
keywords: [kubernetes check, k8s, rbac, cluster-admin, networkpolicy, default-deny, privileged, hostpath, runasnonroot, allowprivilegeescalation, capabilities, requests, limits, latest, digest, secretkeyref, scan_k8s, cnsk]
updated: 0.12.0
questions: How securely is my Kubernetes cluster set up? | What does the Kubernetes check check? | Does CON10ER change anything in the cluster? | How do I apply the suggested NetworkPolicy?
---

The **Kubernetes check** is a [scanner module](hb:schwachstellen/scanner-module). It reads the objects of a cluster and checks them against fixed rules – **read-only**, with the access the Kubernetes environment already has in CON10ER (service account token or kubeconfig). It needs no new credentials and installs nothing in the cluster. If the environment sees only some namespaces, CON10ER checks only those.

## What it checks {#regeln}

| Area | Rules |
|---|---|
| **RBAC** | accounts with `cluster-admin` (except `system:` accounts), roles with `*` in verbs or resources, roles that may read secrets, rights for the `default` service account, automatically mounted service account tokens |
| **Pod security** | `privileged`, `hostNetwork`/`hostPID`/`hostIPC`, `hostPath` volumes (Docker socket, `/`, `/etc` = high), runs as root (no `runAsNonRoot`), `allowPrivilegeEscalation` not `false`, added capabilities (`SYS_ADMIN`, `NET_ADMIN` … = high), writable root file system |
| **Network** | namespaces with pods but without a NetworkPolicy; services of type `LoadBalancer` or `NodePort` |
| **Resources** | containers without CPU/memory limits or without requests |
| **Images** | tag `latest` or no tag, image without digest |
| **Secrets** | passwords and tokens as plain text in `env` instead of `valueFrom.secretKeyRef` (the value is never stored, only start, end and length) |

The namespaces `kube-system`, `kube-public` and `kube-node-lease` and the namespaces of ingress controllers (for NetworkPolicy and NodePort) are left out. What the account may not read (e.g. ClusterRoleBindings) is shown as a note above the findings.

The rules with severity, reason and fix are also in the API (`GET /api/v1/scan-modules/kubernetes/rules`).

## Reading findings {#befunde}

Under [Vulnerabilities › Kubernetes](app:/scans?tab=kubernetes) you choose the cluster. At the top are the findings per area and the quota, below the list with severity, rule, area and object (namespace · object). A click opens the details:

- **Why it matters** – what an attacker could do with it,
- **How to fix it** – as a **manifest** (e.g. a NetworkPolicy `default-deny` for “No NetworkPolicy”) or as a **change of the object** (YAML fragment, e.g. `securityContext`),
- **Exception** – takes a finding out for an object (or the rule in the cluster) with a reason and an expiry date, see [exceptions](hb:schwachstellen/ausnahmen).

Above the findings you see the **assessment**: critical open items mean “Act now”, high ones “Fix soon”, otherwise “Nothing to do”. Exceptions do not count. With an AI connection, the AI explains the result; it only gets the rule, the general title, the severity and the count, no names of clusters, namespaces or objects. More under [Assessment](hb:schwachstellen/scans#einordnung).

## Applying a fix {#anwenden}

**Apply manifest** opens the manifest in the [apply manifest](hb:kubernetes/manifeste) dialog: first the server-side **dry run** shows what changes in the cluster, it is applied only after you confirm (permission `stack:deploy`). CON10ER never applies anything by itself.

The suggested NetworkPolicy allows traffic inside the namespace and from the namespace of the ingress controller. Check first whether other namespaces must reach the pods (e.g. monitoring) and add them.

## When it runs {#wann}

- **By hand:** “Scan now › Kubernetes check” or in the tab itself.
- **By schedule:** under [Settings › Tenant › Scanners](app:/settings/tenant/scanning?tab=schedule) choose the template “Kubernetes check (daily)”.
- **After every manifest:** the switch “Check after every manifest” starts a check of the cluster after every applied manifest.

Every check of a cluster counts as **one scan** of the quota – however many namespaces and objects it has. When the quota is empty, checks by hand and by schedule no longer start.

## The assistant {#assistent}

`scan_k8s` starts a check as a plan (with the price), `list_module_findings` (module `kubernetes`) reads the findings, `k8s_fix_suggestion` returns the manifest or change for a finding. The assistant can apply only through `k8s_apply_manifest` – with a dry run and approval by a person.

## Limits {#grenzen}

- The check sees the objects, not the behaviour: admission controllers (Pod Security Admission, Kyverno, OPA) and runtime protection are not covered.
- Custom resources (e.g. policies of Cilium or Calico) do not count as a NetworkPolicy.
- Pods of jobs and ReplicaSets without a workload object of their own are only counted for the NetworkPolicy.
