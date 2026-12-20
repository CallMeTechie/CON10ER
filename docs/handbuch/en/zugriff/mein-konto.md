---
title: Personal settings
summary: Profile with display name, e-mail address, language, time zone and picture, plus password, second factor, API tokens and signed-in devices in one place.
order: 15
related: [zugriff/passwort-vergessen, zugriff/e-mail-benachrichtigungen, zugriff/zwei-faktor]
open_in: /settings/profile
open_in_label: Profile & e-mail
keywords: [account, profile, e-mail, address, language, time zone, picture, avatar, sessions, devices, confirm]
updated: 0.10.0
---

Everything that only concerns you is under **Settings › Personal** (marked green): **Profile & e-mail**, **Security** (password, second factor, passkeys), **Sessions**, **My notifications**, **Language & display** and **My API access**. You open it with **Settings** at the bottom of the sidebar or from the menu with your name (**Personal settings**). What applies to everyone in the tenant is below under **Tenant** (indigo), what concerns the whole server under **Server** (orange, operators only).

## Profile {#profil}

**Display name**, **language** and **time zone** apply to your account on every device: CON10ER switches to the language when you sign in and uses the time zone for times in the interface and in e-mails. “Browser default” follows the browser.

The **picture** is a PNG, JPEG or WebP image up to 256 KB. The server crops it square, scales it to 256 × 256 pixels and stores it again – metadata such as location or camera is not kept. Without a picture CON10ER shows your initials on a fixed colour.

## E-mail address and sign-in {#e-mail}

Your e-mail address is also your **login name**. You also need it for “Forgot password”, security notices and notifications. On this server every address belongs to exactly one account.

1. Choose **Change address**, enter the new address and your current password. If you set up a second factor, CON10ER asks for it as well.
2. The new address gets a **confirmation link** (valid 24 hours, works once). Until then the page shows **Waiting for confirmation** with **Send link again** and **Discard change**.
3. Until you open the link, you sign in with the **previous address**. Afterwards the new one applies and your other sessions are signed out.

The previous address gets a message with a **“This was not me”** link (valid for 7 days). It drops the change or restores the old address and ends every session; change your password right afterwards.

If you had a username before the update to 0.10.0, it still works in the same field for 90 days; the date is shown under **Profile**. Without an address you keep signing in with the username until you add one.

While no e-mail delivery is set up, CON10ER stores a first address unconfirmed; you confirm it once an administrator sets up email delivery under Settings › Server › E-mail delivery. Accounts from OIDC or LDAP take the address from the provider (confirmed if the provider confirmed it) and change it there.

## Security {#sicherheit}

Change your **password** here – every other session ends. The **second factor** and your **API tokens** are under Security; **Active sessions** lists every signed-in device with its IP address, and you sign out unknown devices one by one.

## For administrators {#admins}

**Settings › Tenant › Users & roles › Users** shows the addresses of all accounts and how they sign in (see [Users and roles](hb:zugriff/benutzer-und-rollen#liste)). When you set an address, the person gets a confirmation link – unless you tick **Treat address as confirmed** because you know for sure it is theirs. Administrators without an address see a hint until they add one or dismiss it.

The AI assistant only reads its own profile and never sees the addresses of other users.
