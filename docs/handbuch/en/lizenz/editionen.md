---
title: Editions and license
summary: What Community does without a license, what Pro and Provider add and how to buy a license.
order: 10
related: [lizenz/eintragen, zugriff/oidc-ldap, hosts/agent]
keywords: [license, licence, edition, community, pro, provider, operator, prices, buy, trial, activ8, hosts, tenants, subscription, lifetime, shop, upgrade, manage subscription, con10er.com]
open_in: /settings/server/license
open_in_label: License
updated: 0.4.0
questions: What does CON10ER do without a license? | What does Pro cost? | How many hosts may I manage? | How do I switch to Provider?
---

CON10ER comes in editions. Without a license it runs as **Community**, with everything you need for operations. A license unlocks functions for teams and service providers. Licenses come from **ACTIV.8**, the vendor's licensing service.

## What Community does {#community}

Community is free and has no time limit. You manage up to **3 hosts** (the local Docker host counts) with everything that belongs to them: containers, stacks, images, networks and volumes, backups, domains and DNS, vulnerability scans, notifications, the audit log and the AI assistant with MCP.

## The editions {#editionen}

| Edition | Price | Hosts | Adds |
|---|---|---|---|
| Community | €0 | 3 | – |
| Pro | €9.90/month, €99/year or €299 lifetime (up to 1.x), incl. VAT | 20 | sign-in with OIDC and LDAP, four-eyes approvals, alert rules, app catalogs from Git, wildcard certificates |
| Provider | €790/year net | unlimited | everything in Pro, 25 tenants, own IP per tenant, custom branding, priority support |
| Provider Unlimited | €1,990/year net | unlimited | like Provider, unlimited tenants |

You can try Pro for 14 days for free. **Settings › Server › License** shows the plans side by side, with your current plan marked. [Open in CON10ER: License](app:/settings/server/license)

Functions that need a license carry the mark **PRO** or **PROVIDER** in the interface.

## Buying {#kaufen}

Buying, changing and cancelling happen in the shop on **con10er.com**. CON10ER only links there: it knows no payment or shop keys.

1. Open **Settings › Server › License**. Under **Plans**, click **Upgrade** on the plan you want. For Pro, the links "€99 / year" and "€299 lifetime" pick another term.
2. The shop opens in a new tab with the plan preselected. You pay there.
3. The license key (`CNTR-…`) comes by e-mail and is in the customer area of the shop. Invoices, devices and offline files are there as well.

**Manage subscription** opens the customer area: change term or plan, change the payment method, cancel. Your current plan carries the mark **CURRENT**; smaller plans show **Change**.

Which shop is linked is set by the operator with `CON10ER_SHOP_URL` (default `https://con10er.com`).

## Back from the shop {#rueckkehr}

After the purchase the shop takes you back to the license page. CON10ER then checks the license at ACTIV.8 at once ("Checking the license again…") and shows the new plan, e.g. "Pro yearly is active. Billed until …". If functions were added, the notice names them; for Provider with a link to the tenants. If you return to the tab without the return link, CON10ER checks again too.

- If the answer takes longer than 30 seconds, **Check again** appears. Your functions do not change in the meantime.
- If you have not entered a key yet, enter the new key from the e-mail under **License key**.
- With an offline license, download the new license file in the customer area and load it under **Server without internet**.

## What a license never does {#garantie}

A missing or expired license **never stops containers and never deletes data**. It only locks the Pro and Provider functions. What you set up with them stays visible and kept, but cannot be changed or set up anew until a valid license is entered again. More under [Expiry and grace period](hb:lizenz/eintragen#ablauf).
