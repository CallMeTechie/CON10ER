---
title: Share the provider connection with tenants
summary: For operators – which tenants use your provider connection, with a monthly limit in euros, usage and a cost estimate. A tenant's own key has precedence.
order: 46
related: [assistent/verbindung, assistent/einstellungen, mandanten/ueberblick]
open_in: /settings/server/ai
open_in_label: AI connection
keywords: [operator, share with tenants, operator key, monthly limit, limit, costs, usage, tokens, prices, billing, paused, 80 percent, new tenants]
questions: How do I share my API key with tenants? | How do I limit the costs per tenant? | How are the costs calculated?
updated: 0.8.0
---

As the operator you connect the assistant to your model provider under **Settings › Server › AI connection** (base URL, model, API key). Below, under **Share with tenants**, you decide who uses this connection – at your cost.

## The table {#tabelle}

Per tenant:

- **Own key:** *stored* or *none*. A tenant's own key always has precedence; nothing then counts against your connection.
- **Use operator key:** on or off. Your own tenant **always** uses it, without a limit.
- **Limit:** monthly limit in euros (empty = no limit).
- **Usage:** the estimated cost this month, with a bar up to the limit.

**This month in total** at the top sums all tenants. **Default for new tenants** decides whether new tenants use the connection automatically and with which monthly limit. Existing tenants without a setting use it as up to 0.7.

## Limit reached {#limit}

When a tenant reaches its limit, **the assistant pauses for it until the end of the month**; it continues on the 1st by itself. At **80 %** and **100 %** you get a message (notification channels with the event `assistant.share.limit` and e-mail to platform administrators); both are in the server audit log. The tenant only sees "paused until …" – not who pays, and nothing of your provider.

## How it is calculated {#kosten}

The costs are an estimate:

1. On every answer of the provider CON10ER counts the reported **input and output tokens**, per tenant and calendar month (UTC).
2. Cost = input tokens / 1000 × **input price** + output tokens / 1000 × **output price**. Enter the prices (€ per 1000 tokens) under **Prices for the cost estimate**; they apply from the next request on, costs already counted do not change.
3. What the provider actually charges is on its invoice – CON10ER does not know discounts, caching or minimum amounts.

Requests over a tenant's own key are counted separately and never against your limit.

> [!TIP]
> Set your provider's prices before you hand out limits – with the placeholder prices the usage is only approximate.
