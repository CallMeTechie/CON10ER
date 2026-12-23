/**
 * The conversation of the assistant dock (0.8.0): one per user across all pages.
 * Loads and sends messages (with the page context), keeps the plans of the
 * conversation fresh and reports the changes of running plans to the pages.
 */
import { api, call, errorMessage } from '#lib/api/client.ts';
import {
	approvalSummary,
	assistantUsage,
	type ApprovalRequest,
	type ConversationDetail,
	type DecideOptions
} from '#lib/approvals.svelte.ts';
import { buildTurns, endedNow, mergeMessages, reportPlanResult } from '#lib/assistantchat.ts';
import { assistantChanges, assistantDock, type ContextItem } from '#lib/assistantdock.svelte.ts';
import { session } from '#lib/session.svelte.ts';
import { toasts } from '#lib/toast.svelte.ts';
import { m } from '#lib/i18n.ts';

/** A finished plan the toast offers to undo. */
export interface DoneNotice {
	approval: ApprovalRequest;
	at: number;
}

class DockChat {
	current = $state<ConversationDetail | undefined>();
	sending = $state(false);
	pendingText = $state('');
	/** The conversation the pending message belongs to. */
	#pendingFor = $state('');
	loading = $state(false);
	plans = $state<Record<string, ApprovalRequest>>({});
	acting = $state('');
	/** The plan that just finished (toast "Geändert durch den Assistenten"). */
	done = $state<DoneNotice | undefined>();
	#loadedFor = '';
	#loadSeq = 0;
	/** The conversation in which the assistant checks the result of a plan. */
	#checkingFor = $state('');
	/** Plans that ended while the person watched and that the assistant still has to check. */
	#ended = new Set<string>();
	/** Step statuses seen per plan, to notice steps that just finished. */
	#seen = new Map<string, string[]>();

	get turns() {
		return this.current ? buildTurns(this.current.messages) : [];
	}

	/** The message being answered, when it belongs to the shown conversation. */
	get pendingHere(): string {
		return this.#pendingFor === (this.current?.id ?? '') ? this.pendingText : '';
	}

	/** The assistant checks the result of a plan of the shown conversation. */
	get checkingHere(): boolean {
		return !!this.#checkingFor && this.#checkingFor === this.current?.id;
	}

	get planIds(): string[] {
		return this.turns.flatMap((t) =>
			t.kind === 'assistant'
				? t.segments.flatMap((s) => (s.kind === 'plan' ? [s.approvalId] : []))
				: []
		);
	}

	/** The newest plan of the conversation that waits for a decision or runs. */
	get activePlan(): ApprovalRequest | undefined {
		const ids = this.planIds;
		for (let i = ids.length - 1; i >= 0; i--) {
			const p = this.plans[ids[i] ?? ''];
			if (p && (p.status === 'pending' || p.status === 'approved' || p.status === 'waiting'))
				return p;
		}
		return undefined;
	}

	async load(id: string, force = false) {
		const seq = ++this.#loadSeq;
		if (!id) {
			this.current = undefined;
			this.#loadedFor = '';
			return;
		}
		if (!force && id === this.#loadedFor && this.current) return;
		this.loading = true;
		try {
			const c = await call(
				api.GET('/assistant/conversations/{conversationId}', {
					params: { path: { conversationId: id } }
				})
			);
			if (seq !== this.#loadSeq) return; // another one was opened meanwhile
			this.current = c;
			this.#loadedFor = id;
			await this.refreshPlans(true);
		} catch {
			if (seq !== this.#loadSeq) return;
			// The conversation is gone (deleted, other tenant): start a new one.
			this.current = undefined;
			this.#loadedFor = '';
			assistantDock.setConversation('');
		} finally {
			if (seq === this.#loadSeq) this.loading = false;
		}
	}

	async newConversation() {
		this.current = undefined;
		this.#loadedFor = '';
		this.plans = {};
		assistantDock.setConversation('');
	}

	async #ensure(): Promise<string> {
		if (this.current) return this.current.id;
		const c = await call(api.POST('/assistant/conversations', { body: {} }));
		this.current = { ...c, busy: false, messages: [] };
		this.#loadedFor = c.id;
		assistantDock.setConversation(c.id);
		return c.id;
	}

	async send(text: string, context: ContextItem[]): Promise<boolean> {
		const msg = text.trim();
		if (!msg || this.sending) return false;
		this.sending = true;
		this.pendingText = msg;
		this.#pendingFor = this.current?.id ?? '';
		try {
			const id = await this.#ensure();
			this.#pendingFor = id;
			const added = await call(
				api.POST('/assistant/conversations/{conversationId}/messages', {
					params: { path: { conversationId: id } },
					body: { text: msg, context: context.length ? context : undefined }
				})
			);
			if (this.current && this.current.id === id) {
				// The first message names the conversation (as the server does).
				if (!this.current.messages.length || !this.current.title)
					this.current.title = msg.split(/\s+/).join(' ').slice(0, 80);
				this.current.messages = mergeMessages(this.current.messages, added);
				this.current.busy = false;
			}
			if (added.some((mm) => mm.blocks.some((b) => b.approvalId))) void approvalSummary.refresh();
			await this.refreshPlans(true);
			return true;
		} catch (err) {
			toasts.error(m.ai_chat_send_failed(), errorMessage(err));
			if (this.current) await this.load(this.current.id, true);
			return false;
		} finally {
			this.sending = false;
			this.pendingText = '';
		}
	}

	/** Loads the plans that are new or still open; reports finished steps. */
	async refreshPlans(all = false) {
		// Reloaded while an answer was being written: it appears when it is done.
		if (!all && this.current?.busy && !this.sending) return this.load(this.current.id, true);
		const known = this.planIds;
		const rest = known.flatMap((id) => {
			const c = this.plans[id]?.continuationId;
			return c ? [c] : [];
		});
		const ids = [...known, ...rest].filter((id) => {
			const p = this.plans[id];
			return (
				all ||
				!p ||
				p.status === 'pending' ||
				p.status === 'approved' ||
				p.status === 'waiting' ||
				p.status === 'scheduled'
			);
		});
		if (!ids.length) return;
		const got = await Promise.all(
			ids.map((approvalId) =>
				call(api.GET('/approvals/{approvalId}', { params: { path: { approvalId } } })).catch(
					() => undefined
				)
			)
		);
		const next = { ...this.plans };
		for (const a of got) {
			if (!a) continue;
			this.#notice(this.plans[a.id], a);
			next[a.id] = a;
		}
		this.plans = next;
		void this.#check();
	}

	/** Lets the assistant check the result of a plan that ended, without a question. */
	async #check() {
		const conv = this.current;
		const id = [...this.#ended].find((x) => this.planIds.includes(x));
		if (!id || !conv || conv.busy || this.sending) return;
		this.#ended.delete(id);
		this.sending = true;
		this.#checkingFor = conv.id;
		try {
			const added = await reportPlanResult(conv.id, id);
			if (this.current?.id === conv.id) {
				this.current.messages = mergeMessages(this.current.messages, added);
				await this.refreshPlans(true);
			}
		} finally {
			this.sending = false;
			this.#checkingFor = '';
		}
	}

	/** Emits the steps that finished since the last look; a finished plan raises the toast. */
	#notice(before: ApprovalRequest | undefined, a: ApprovalRequest) {
		const seen = this.#seen.get(a.id) ?? before?.steps.map((s) => s.status) ?? [];
		const now = a.steps.map((s) => s.status);
		this.#seen.set(a.id, now);
		if (!before) {
			// Run without asking within the answer that just arrived: the pages show it too.
			if (a.autonomous && a.executedAt && Date.now() - Date.parse(a.executedAt) < 120_000) {
				for (const s of a.steps)
					if (s.status === 'succeeded' && s.target)
						assistantChanges.emit({ target: s.target, step: s, approvalId: a.id });
				void assistantUsage.refresh();
			}
			return;
		}
		if (endedNow(before, a) && !session.vendorView) this.#ended.add(a.id);
		a.steps.forEach((s, i) => {
			if (s.status === 'succeeded' && seen[i] !== 'succeeded' && s.target)
				assistantChanges.emit({ target: s.target, step: s, approvalId: a.id });
		});
		if (before.status === 'approved' && a.status === 'executed') {
			this.done = { approval: a, at: Date.now() };
			void assistantUsage.refresh();
		}
		if (before.status === 'approved' && a.status === 'failed')
			toasts.error(m.dock_plan_failed({ title: a.title }), a.error);
	}

	set(a: ApprovalRequest) {
		this.#notice(this.plans[a.id], a);
		this.plans = { ...this.plans, [a.id]: a };
		void this.#check();
	}

	async decide(a: ApprovalRequest, approve: boolean, opts?: DecideOptions) {
		this.acting = a.id;
		try {
			const next = approve
				? await call(
						api.POST('/approvals/{approvalId}/approve', {
							params: { path: { approvalId: a.id } },
							body: {
								steps: opts?.steps,
								schedule: opts?.schedule,
								confirmations: opts?.confirmations,
								secrets: opts?.secrets
							}
						})
					)
				: await call(
						api.POST('/approvals/{approvalId}/reject', {
							params: { path: { approvalId: a.id } },
							body: {}
						})
					);
			this.set(next);
			if (!approve) toasts.success(m.approval_rejected_toast());
			else if (next.status === 'scheduled') toasts.success(m.asst2_scheduled_toast());
			void approvalSummary.refresh();
			return true;
		} catch (err) {
			toasts.error(m.approval_decide_failed(), errorMessage(err));
			return false;
		} finally {
			this.acting = '';
		}
	}

	async pause(a: ApprovalRequest) {
		try {
			this.set(
				await call(
					api.POST('/approvals/{approvalId}/pause', { params: { path: { approvalId: a.id } } })
				)
			);
			toasts.success(m.dock_pause_toast());
		} catch (err) {
			toasts.error(m.dock_pause_failed(), errorMessage(err));
		}
	}

	async undo(a: ApprovalRequest): Promise<boolean> {
		this.acting = a.id;
		try {
			await call(
				api.POST('/approvals/{approvalId}/undo', { params: { path: { approvalId: a.id } } })
			);
			toasts.success(m.dock_undo_toast());
			this.done = undefined;
			const fresh = await call(
				api.GET('/approvals/{approvalId}', { params: { path: { approvalId: a.id } } })
			);
			this.set(fresh);
			const t = fresh.steps.find((s) => s.target?.kind === 'stack')?.target;
			const st = fresh.steps.find((s) => s.target?.kind === 'stack');
			if (t && st) assistantChanges.emit({ target: t, step: st, approvalId: a.id });
			return true;
		} catch (err) {
			toasts.error(m.dock_undo_failed(), errorMessage(err));
			return false;
		} finally {
			this.acting = '';
		}
	}

	async cancel(a: ApprovalRequest) {
		try {
			this.set(
				await call(
					api.POST('/approvals/{approvalId}/cancel', { params: { path: { approvalId: a.id } } })
				)
			);
		} catch (err) {
			toasts.error(m.approval_cancel_failed(), errorMessage(err));
		}
	}
}

export const dockChat = new DockChat();
