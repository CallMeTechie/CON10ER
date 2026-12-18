---
title: Providers and sub-tenants
summary: A provider manages its own customers as sub-tenants – within the quota the operator gives it.
order: 50
related: [mandanten/verwalten, mandanten/ansicht-uebernehmen, lizenz/editionen]
open_in: /settings/provider/sub-tenants
open_in_label: Sub-tenants
keywords: [provider, reseller, sub-tenant, quota, customers, provider administrator]
updated: 0.6.0
---

A provider is a tenant that looks after customers of its own – for example an IT service company that runs containers for several law firms and practices. Every customer is a **sub-tenant**: it only sees itself, the provider sees all of its sub-tenants, the operator sees everything.

## Setting up a provider (operator) {#einrichten}

Providers belong to the **Provider edition**. Under **Settings › Server › Tenants** you create a tenant **as provider** or turn an existing one into a provider on its detail page with **Make provider**. Under **Change quota** you set how many sub-tenants, hosts and how much storage the provider may have in total. Every sub-tenant counts against the number of tenants of your licence like any tenant.

The tenant list shows providers as a tree: the provider with its sub-tenants indented below. The operator still assigns hosts.

## Managing sub-tenants (provider administrators) {#verwalten}

The administrators of a provider tenant find the purple **Provider** group in the settings:

- **Sub-tenants** – create, add an administrator, change quotas, suspend and **Open**.
- **Quotas** – what the operator gives you and how you distribute it. A sub-tenant never gets more than the provider has left.
- **Branding** – logo and colour for your customers; comes in a later version.

The tenant switcher only shows your provider and its sub-tenants. In a sub-tenant you work with the permissions of its administrators; neither you nor your customers see the server settings.

## Take over view for providers {#ansicht}

If the operator allows “Operators and provider administrators” under **Support access**, provider administrators may take over the view of their own sub-tenants – never that of other tenants. The operator can also take over the **provider view** (purple frame) and switch within it between the provider and its sub-tenants.
