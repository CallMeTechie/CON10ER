/**
 * How independently the built-in assistant works for the signed-in person: "Nur ansehen",
 * "Immer fragen" or "Selbständig". The server decides and enforces it, this only shows it.
 */
import { api, call } from '#lib/api/client.ts';
import type { components } from './api/schema';
import { m } from '#lib/i18n.ts';

export type AutonomyLevel = components['schemas']['AutonomyLevel'];
export type AssistantAutonomy = components['schemas']['AssistantAutonomy'];

export const autonomyLevels: AutonomyLevel[] = ['read', 'ask', 'auto'];

export const autonomyName = (l: AutonomyLevel) =>
	({ read: m.asst_level_read, ask: m.asst_level_ask, auto: m.asst_level_auto })[l]();
export const autonomyText = (l: AutonomyLevel) =>
	({ read: m.asst_level_read_text, ask: m.asst_level_ask_text, auto: m.asst_level_auto_text })[l]();

class AutonomyStore {
	value = $state<AssistantAutonomy | undefined>();
	/** The settings behind the gear; one dialog for the dock and the page. */
	open = $state(false);
	#user = '';

	/** Loads the level of a person; a failure leaves the texts without a level. */
	async load(user: string, force = false) {
		if (!user || (!force && user === this.#user && this.value)) return;
		if (user !== this.#user) this.value = undefined;
		this.#user = user;
		const v = await call(api.GET('/assistant/autonomy')).catch(() => undefined);
		if (user === this.#user && v) this.value = v;
	}

	async setLevel(level: AutonomyLevel) {
		this.value = await call(api.PUT('/assistant/autonomy', { body: { level } }));
	}

	async noticeSeen() {
		if (this.value) this.value = { ...this.value, noticePending: false };
		await call(api.PUT('/assistant/autonomy', { body: { noticeSeen: true } })).catch(
			() => undefined
		);
	}

	get level(): AutonomyLevel | undefined {
		return this.value?.effective;
	}
}

export const assistantAutonomy = new AutonomyStore();
