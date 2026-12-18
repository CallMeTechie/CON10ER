/**
 * Count of new requests in the Support-Eingang for the tab badge (0.6.0).
 */
import { api, call } from '#lib/api/client.ts';
import type { SupportRequestSummary } from '#lib/supportrequests.ts';

class SupportInbox {
	fresh = $state(0);
	#loaded = 0;

	set(list: SupportRequestSummary[]) {
		this.fresh = list.filter((r) => r.status === 'new').length;
		this.#loaded = Date.now();
	}

	async refresh(force = false) {
		if (!force && Date.now() - this.#loaded < 30_000) return;
		this.#loaded = Date.now();
		try {
			this.set(await call(api.GET('/support/requests', { params: { query: { scope: 'inbox' } } })));
		} catch {
			// the badge is optional
		}
	}
}

export const supportInbox = new SupportInbox();
