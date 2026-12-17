---
title: Kubernetes
summary: Connect a Kubernetes cluster directly through its API server, with the token of a service account or a kubeconfig. Nothing of CON10ER runs inside the cluster.
order: 60
runtimes: [kubernetes]
related: [hosts/kubernetes#kubeconfig, hosts/kubernetes#rechte, kubernetes/workloads, kubernetes/manifeste, zugriff/dienstkonten-und-tokens]
open_in: /hosts/new?type=kubernetes
open_in_label: Add host
keywords: [kubernetes, k8s, k3s, cluster, kubeconfig, namespace, service account, token, rbac, clusterrole, api server, 6443]
updated: 0.4.0
questions: How do I connect a Kubernetes cluster? | Which permissions does CON10ER need in the cluster? | Why is my cluster offline?
---

CON10ER talks directly to the API server of your cluster, just like `kubectl` does. You don't install anything in the cluster: no agent and no operator. You only need a way to sign in: the token of a service account or a kubeconfig.

Afterwards the navigation on the left shows **Workloads**, **Pods**, **Services & Ingress**, **ConfigMaps & Secrets** and **Nodes** instead of containers and stacks. How to work there is described in [Workloads and pods](hb:kubernetes/workloads) and [Applying manifests](hb:kubernetes/manifeste).

## Signing in to the cluster {#anmeldung}

There are two ways:

- **API server + service account token** (recommended): you create an account just for CON10ER in the cluster and give it exactly the permissions it needs. Later you can also see in the cluster what CON10ER did.
- **Upload a kubeconfig**: handy if you already have one. You then pick the context. CON10ER only accepts kubeconfigs with embedded credentials, see [Kubeconfig](#kubeconfig).

## API server URL {#api-server}

This is the address `kubectl` uses to reach your cluster, for example `https://k8s-hel1.example.de:6443`. You find it in your kubeconfig under `clusters[].cluster.server` or with:

```bash Terminal
kubectl config view --minify -o jsonpath='{.clusters[0].cluster.server}'
```

The URL must start with `https://`. CON10ER must be able to reach the API server over the network.

## CA certificate of the cluster {#ca}

To be sure it talks to your cluster and not to another machine, CON10ER checks the certificate of the API server. For that it needs the CA certificate of the cluster in PEM format (starts with `-----BEGIN CERTIFICATE-----`).

```bash Terminal
kubectl config view --raw --minify \
  -o jsonpath='{.clusters[0].cluster.certificate-authority-data}' | base64 -d
```

If you leave the field empty, CON10ER checks against the well-known public CAs. That only fits if your API server has a certificate from a public CA. After the test CON10ER shows the fingerprint of the CA and how long it is valid.

## Service account token {#token}

A service account is a user just for programs. CON10ER signs in to the cluster with it. The token is its password. Give the account only the permissions CON10ER needs.

1. On the page **Add host**, download **con10er-rbac.yaml** and apply it in the cluster.
2. Create a token that is valid for one year.
3. Paste the token into the field **Service account token** and click **Test connection**.

```bash Terminal
kubectl apply -f con10er-rbac.yaml
kubectl -n con10er create token con10er \
  --duration=8760h
```

CON10ER stores the token encrypted with the server key (`CON10ER_SECRET_KEY`) and never shows it again.

> [!WARNING]
> When the token expires, the cluster goes offline. The host list shows the expiry date like it does for certificates. Create a new token in time, remove the cluster and add it again with the new token.

## Using a kubeconfig instead of a token {#kubeconfig}

Instead of URL and token you can paste a kubeconfig or load it from a file. CON10ER reads its contexts and you pick one. Without a choice, the current context applies.

CON10ER only takes kubeconfigs that contain their credentials themselves: a token or the fields `certificate-authority-data`, `client-certificate-data` and `client-key-data`. CON10ER refuses references to files, `exec` plugins (for example for AWS, Google Cloud or Azure) and `auth-provider`, because the server would have to start programs or read files for them. This is how you get a suitable kubeconfig:

```bash Terminal
kubectl config view --raw --minify --flatten > con10er.kubeconfig
```

> [!TIP]
> For cloud clusters with an exec plugin, better create a [service account](#token). It is also safer, because CON10ER then does not get your personal permissions.

## Scope {#reichweite}

Here you decide which namespaces CON10ER shows and may change.

- **Only these namespaces**: enter the namespaces or click **Fetch namespaces** and pick from the list. The service account then only needs permissions in these namespaces. CON10ER shows nothing else and does not apply manifests to other namespaces.
- **All namespaces**: CON10ER sees the whole cluster. The service account then needs a ClusterRole with permissions in all namespaces.

**Fetch namespaces** only works if the account may list namespaces (`con10er-cluster-read` in con10er-rbac.yaml). Otherwise you type the names yourself.

## Which permissions does CON10ER need? {#rechte}

The file **con10er-rbac.yaml** from the page **Add host** creates everything CON10ER needs:

- the namespace `con10er` with the service account `con10er`,
- the ClusterRole `con10er-operator`: read pods, logs, services, ConfigMaps, Secrets and workloads, change and scale workloads, create and change objects, `exec` in pods,
- a RoleBinding per namespace of your scope (a ClusterRoleBinding for all namespaces),
- the ClusterRole `con10er-cluster-read`, so CON10ER may read nodes and namespaces,
- from 0.4 on the namespace `con10er-system` with the role `con10er-edge` for the Edge agent of CON10ER Edge (deployment, secret, NetworkPolicy, port forward).

The connection test checks in every namespace whether CON10ER may read, change Deployments, read logs and use `exec`. If something is missing, you see a warning. You may leave permissions out, for example `pods/exec`: then there simply is no terminal.

> [!NOTE]
> To show the keys of Secrets, CON10ER has to read Secrets. CON10ER never shows the values, neither in the interface nor to the assistant.

## Connecting the cluster {#verbinden}

1. Open **Hosts** and click **Add host**. [Open in CON10ER: Add host](app:/hosts/new?type=kubernetes)
2. Under **1 · Connection type**, choose the card **Kubernetes**.
3. Choose **API server + service account token** and enter URL, CA and token, or load a kubeconfig.
4. Set the **Scope**.
5. Click **Test connection**. On success CON10ER shows the Kubernetes version, the number of nodes and the checked permissions.
6. Enter a name on the right, optionally location and labels, and click **Add cluster**.

The cluster appears in the host list with the badge **Kubernetes**. When you pick it in the environment switcher on the left, the navigation shows the Kubernetes pages.

## Domains for Kubernetes services {#domains}

From 0.4 on services get domains through CON10ER Edge. For this something of CON10ER does run in the cluster: the Edge agent in the namespace `con10er-system`, without rights in the cluster and with a NetworkPolicy that allows the targets of the routes only. How it works is in [Platforms and entrance](hb:hosts/plattformen#kubernetes).

## What Kubernetes does not have {#grenzen}

- **Backups** and **vulnerability scans** are only available for Docker and Podman in 0.2.0. For a cluster they are greyed out in the navigation and marked "Docker only".
- **Host statistics and host terminal** do not exist. You see the nodes on the page **Nodes**.
- To change the connection of a cluster (token, kubeconfig, scope), remove it and add it again.
