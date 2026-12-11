---
title: Workloads and pods
summary: View Deployments, StatefulSets and DaemonSets, check pods, read logs, open a terminal, restart and scale.
order: 10
runtimes: [kubernetes]
related: [hosts/kubernetes, kubernetes/manifeste]
open_in: /kubernetes/workloads
open_in_label: Workloads
keywords: [kubernetes, workload, deployment, statefulset, daemonset, pod, crashloopbackoff, restarts, logs, terminal, exec, rollout restart, scale, replicas, service, ingress, configmap, secret, node]
updated: 0.2.0
questions: Why is my pod in CrashLoopBackOff? | How do I restart a deployment? | How do I open a terminal in a pod?
---

When you pick a Kubernetes cluster on the left, the navigation shows the pages of this cluster. Everything you see there comes live from the cluster. CON10ER stores none of it.

## Choosing a namespace {#namespace}

At the top right of every page you choose the **Namespace**. **All** shows all namespaces of the scope you set when [connecting the cluster](hb:hosts/kubernetes#reichweite). CON10ER remembers your choice per cluster.

The line below the title shows the name and version of the cluster, the number of nodes and how many namespaces CON10ER can access.

## Workloads {#workloads}

The page **Workloads** lists Deployments, StatefulSets and DaemonSets. The switches above the table filter by kind.

- **Ready** shows how many pods are ready and how many there should be. Green means all are ready, orange means some are missing.
- **Image** is the image of the first container. If a workload has several containers, "+1" and so on follows.
- **Age** is the time since creation (d = days).

Click a name. The pods of this workload then appear below.

## Pods {#pods}

For every pod you see the **Status**, the **Restarts**, the **Node** and the **Age**. The status is the same one `kubectl get pods` shows, for example `RUNNING`, `PENDING` or `CRASHLOOPBACKOFF`.

**CrashLoopBackOff** means: the container starts, crashes, and Kubernetes waits longer and longer before the next try. Below the table CON10ER shows the **last termination**: the message, the exit code and when it happened. If the container left no termination message, CON10ER takes the last line of its log, because that is usually where the error is.

The page **Pods** shows all pods of the namespace. **Problems only** hides healthy pods.

## Logs and terminal {#logs}

Next to every pod there are two buttons:

- **Logs** opens the log of the pod. It follows live, and you can filter and pause. If the pod has several containers, choose the container at the top.
- **Terminal** opens a shell in the container (`kubectl exec`). This only works for running pods.

Terminal sessions are noted in the audit log like those of containers and are recorded if recordings are switched on.

## Restart, scale, YAML {#aktionen}

Above the pod table there are three actions:

- **Restart** replaces the pods one after the other with new ones, like `kubectl rollout restart`. The service stays reachable if there is more than one pod.
- **Scale** sets the number of replicas of a Deployment or StatefulSet. 0 stops all pods. DaemonSets run on every node and cannot be scaled.
- **YAML** shows the object as it is stored in the cluster.

> [!NOTE]
> Restarts and scaling are written to the audit log. Who may use them is described under [Permissions](#rechte).

## Services & Ingress {#services}

Here you see Services with type, cluster IP, ports and external addresses, and below them the Ingresses with hosts, paths and the Service they lead to. A click on the name shows the YAML.

## ConfigMaps & Secrets {#configmaps}

The page lists ConfigMaps and Secrets with their **keys**. CON10ER never shows the values of Secrets. For ConfigMaps a click on the name opens the YAML with the values.

## Nodes {#nodes}

**Nodes** shows the machines of the cluster: whether they are ready, their roles, the Kubernetes version, the internal IP, CPU and memory and how many pods run on them. The service account needs the ClusterRole `con10er-cluster-read` for this.

## Permissions {#rechte}

For Kubernetes CON10ER uses the same permissions as for containers, each per environment:

| Action | Permission |
|---|---|
| View the pages | `container:read` |
| Read logs | `container:logs` |
| Terminal | `container:exec` |
| Restart | `container:restart` |
| Scale, apply manifests | `stack:deploy` |

What CON10ER may do inside the cluster is decided by the service account. Both have to fit.
