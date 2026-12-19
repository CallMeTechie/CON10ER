import { m } from '#lib/i18n.ts';

/**
 * Model providers offered in the AI connection forms (0.8.1). The chat speaks the Anthropic
 * Messages API; a preset fills in the provider's address, "custom" takes any compatible
 * endpoint (gateway, own server) with an address of its own.
 */
export type AiProviderId = 'anthropic' | 'custom';

export interface AiProvider {
	id: AiProviderId;
	label: () => string;
	/** Base URL without /v1; empty for an own address. */
	url: string;
}

export const AI_PROVIDERS: AiProvider[] = [
	{ id: 'anthropic', label: () => 'Anthropic', url: 'https://api.anthropic.com' },
	{ id: 'custom', label: m.aiform_provider_custom, url: '' }
];

/** The provider a stored address belongs to; an empty address is the default (Anthropic). */
export function providerFor(url: string): AiProviderId {
	const u = url.trim().replace(/\/+$/, '');
	if (!u) return 'anthropic';
	return AI_PROVIDERS.find((p) => p.url && p.url === u)?.id ?? 'custom';
}
