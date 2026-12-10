---
title: Kubernetes
summary: Connect Kubernetes clusters with a kubeconfig or a service account. Coming with version 0.2.0.
order: 60
runtimes: [kubernetes]
related: [hosts/swarm, zugriff/dienstkonten-und-tokens]
keywords: [kubernetes, k8s, cluster, kubeconfig, namespace, pod, workload, service account token]
status: planned
updated: 0.2.0
---

CON10ER will be able to connect Kubernetes clusters, either with a kubeconfig or with the API server address and the token of a service account in the cluster.

## What is planned {#geplant}

- Look at namespaces, workloads and pods.
- Read logs and open a terminal in pods.
- Apply manifests, with a preview of the changes (diff).
- Limit the scope to selected namespaces.

This article will be completed together with the feature.
