---
title: Dev-Box (Debian)
summary: Debian for the terminal, prepared for Claude Code – install, sign in, connect to GateControl, work over SSH, update and back up.
order: 27
runtimes: [docker]
related: [app-vorlagen/installieren, app-vorlagen/aktualisieren, container/logs-und-terminal]
open_in: /apps
open_in_label: Apps
keywords: [dev-box, claude code, claude, debian, terminal, ssh, tmux, gatecontrol, agent, development, node, python, github]
updated: 0.12.0
questions: How do I use Claude Code in CON10ER? | How do I connect the Dev-Box to GateControl? | What does the Dev-Box keep after an update?
---

The Dev-Box is a **Debian for development in the terminal**. It comes with Git, the GitHub CLI (`gh`), Node.js, Python, a C/C++ compiler, ripgrep, tmux and the GateControl agent. It is prepared for using **Claude Code**: the container installs it on its first start with Anthropic's installer. It is not part of the image, and CON10ER does not change it.

You need a host of your own (the Dev-Box is not available in CON10ER Cloud) with at least **4 GB of RAM**, and for Claude Code your own access with Anthropic – a subscription or an API key.

## Install {#installieren}

1. Open **Apps › Dev-Box (Debian)** and choose the host.
2. If you use GateControl, fill in its fields ([see below](#gatecontrol)). Otherwise leave them empty.
3. Click **Install**. No domain or port is needed.

The first start downloads Claude Code. The log of the container says “Claude Code is ready” when it is done. Without internet the Dev-Box starts anyway and tries again later by itself.

## Work with Claude Code {#claude-code}

1. In the stack, open the container and there [Logs & terminal](hb:container/logs-und-terminal#terminal). You are the user `dev` in the folder `~/projects`.
2. Type `claude`.
3. Sign in: open the link it shows in your browser and paste the code into the terminal. You do this only once; the sign-in is kept in the volume `home`.

When you close the terminal, what runs in it ends as well. With **tmux** it keeps working: type `tmux new -A -s work` first and then `claude`. The same command brings you back later.

> [!NOTE]
> CON10ER does not ask for credentials of Anthropic. Terminal sessions are [recorded](hb:container/logs-und-terminal#terminal) by default, though: whoever may read the audit log sees what the terminal showed.

## Connect to GateControl {#gatecontrol}

With GateControl you reach the Dev-Box over SSH in the plugin **Remote access**, without opening a port.

1. Create a code in the GateControl portal under **My devices › Add device**. It is valid for 10 minutes and only once.
2. Enter the **GateControl address** and the **device code** in the form of the Dev-Box and install.

The Dev-Box signs in when it starts and shares SSH for `dev`. In the terminal, `gatecontrol-agent status` shows how it stands.

**The code had expired or was wrong?** The Dev-Box runs anyway. Create a new code and type in the terminal:

```bash Terminal of the Dev-Box
gatecontrol-connect 7F3A-91C2-0B5D-E448
```

**GateControl only later?** Without a GateControl address the container gets no rights on the network. Add them to the service `dev-box` in the stack, deploy, and then connect with `gatecontrol-connect https://gate.example.org <code>`:

```yaml compose.yaml
    cap_add:
      - NET_ADMIN
```

The host needs a **kernel with WireGuard** (all current Linux kernels from 5.6). Without it the log says “WireGuard not up”.

## SSH through GateControl {#ssh}

When you connect, Remote access asks for the code of the Dev-Box: `gatecontrol-agent code` shows it. The request then waits **30 seconds for your confirmation** in the terminal of the Dev-Box:

```bash Terminal of the Dev-Box
gatecontrol-agent requests
sudo gatecontrol-agent allow <id>
```

If you do not want to confirm every time, switch on **SSH without confirmation** in the form or type `sudo gatecontrol-agent confirm code` later. Then the code is enough: **whoever has it is in the Dev-Box without being asked** and can do everything there that you can. `sudo gatecontrol-agent confirm ask` switches back.

The SSH service only starts once `~/.ssh/authorized_keys` holds a key. It accepts keys only, only for `dev`, never passwords and never root. GateControl's key only works from the GateControl server. No port is open on the host; other containers in the same network see the service but do not get in without a key.

## Update {#update}

Claude Code updates itself. Debian, the tools and the GateControl agent are renewed by an [update of the app](hb:app-vorlagen/aktualisieren).

| Stays | Is gone after an update |
|---|---|
| everything in `/home/dev`: projects, Claude Code, sign-ins, `npm install -g` | packages installed with `sudo apt install` – install them again |
| the connection to GateControl and the SSH host key (volume `state`) | other files outside `/home/dev` |

Running programs end with an update. Save your work first.

## Back up {#sicherung}

The backup covers both volumes. It therefore also contains your **credentials**: the sign-in of Claude Code, the GitHub token, SSH keys and the token of GateControl. Use an encrypted backup target and only give access to people you trust with these.

## Security {#sicherheit}

- **Claude Code can do everything in the Dev-Box that you can do there.** `dev` may use `sudo` without a password so that tools can be installed. Inside the Dev-Box `dev` is therefore as good as root and can also read the token of GateControl and confirm connections. This does not lead to the host: the container has no access to Docker and does not run privileged.
- **Do not put access to production systems into it** – no customer data, no keys with full rights. For GitHub, use a token that only reaches the repositories you need.
- **Network:** the Dev-Box reaches the internet and the networks of the host like any other container. With GateControl the VPN is added as far as GateControl allows the device.
- **Terminal:** whoever has the right `container:exec` for the host in CON10ER can open the Dev-Box too and works with your sign-ins.

To end the connection, type `sudo gatecontrol-agent unenroll` and block the device in GateControl under **My devices**.
