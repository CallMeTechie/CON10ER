---
title: Connection of the assistant
summary: Whether the built-in chat is set up for your tenant – and how to add your own model provider with your own key. An own key has precedence.
order: 45
related: [assistent/einstellungen, assistent/seitenleiste, assistent/chat]
open_in: /settings/tenant/assistant?sub=connection
open_in_label: AI assistant › Connection
keywords: [connection, set up, own key, api key, model provider, provider, model, load models, model list, base url, paused, test connection, password manager, autofill]
questions: Is the assistant set up for us? | Can we use our own API key? | How do I choose the model? | Why is the assistant paused?
updated: 0.8.0
---

Under **Settings › Tenant › AI assistant › Connection** you see whether the built-in chat is ready for your tenant, and you can add your own model provider.

## Built-in chat {#status}

- **Set up:** When the assistant is set up, it is available to everyone in your tenant – in the panel on every page, with the rights of the person asking. Nothing to do for you.
- **Not set up:** No model provider is connected for your tenant yet. With your own key (below) you set it up yourself.
- **Paused:** The assistant pauses until the end of the month and is available again from the 1st. With your own key it works again right away.

## Own model provider {#eigener-anbieter}

Optional. The form leads through the setup in three steps – just like the server's AI connection:

1. Choose the **provider**. For a preset provider the **base URL** is already set. For a gateway or an own server choose **Own or compatible provider** and enter the base URL (without `/v1`) yourself, e.g. `https://llm.example.com`.
2. Enter the **API key**. It is stored encrypted and never shown again.
3. Choose the **model**: **Load models** asks the provider for its list with your key, then you pick the model in the dropdown (e.g. `assist-standard`). **Reload** fetches the list again. If the provider offers no list or your model is missing, enter it by hand under **Enter another model …**.

The list is only requested with the key you enter or have stored for your tenant. Without an own key the dropdown stays empty.

The fields are marked so that browsers and password managers do not fill in your login there.

**An own key has precedence:** once saved, the chat of your tenant only uses it. **Test connection** asks the provider for its models; **Delete stored key** goes back to the setup without an own key.

The tenant's administrators may change this (permission `assistant:manage`); every change is in the audit log, the key never.

> [!NOTE]
> Tools, approval levels and the emergency stop apply whichever provider answers – see [Levels, tools and emergency stop](hb:assistent/einstellungen).
