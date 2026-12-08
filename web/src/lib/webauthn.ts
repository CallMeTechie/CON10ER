/**
 * WebAuthn helpers for the browser API. The server sends ceremony options as JSON with
 * binary values base64url-encoded and expects the resulting PublicKeyCredential as JSON
 * in the same encoding; navigator.credentials works with ArrayBuffers.
 */
import { ApiFailure } from '#lib/api/client.ts';
import { m } from '#lib/i18n.ts';

type Json = Record<string, unknown>;

/** Decodes base64url (with or without padding) into an ArrayBuffer. */
export function fromBase64url(value: string): ArrayBuffer {
	const b64 = value.replace(/-/g, '+').replace(/_/g, '/');
	const padded = b64 + '='.repeat((4 - (b64.length % 4)) % 4);
	const bin = atob(padded);
	const out = new Uint8Array(bin.length);
	for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
	return out.buffer;
}

/** Encodes bytes as base64url without padding. */
export function toBase64url(value: ArrayBuffer | ArrayBufferView): string {
	const bytes =
		value instanceof ArrayBuffer
			? new Uint8Array(value)
			: new Uint8Array(value.buffer, value.byteOffset, value.byteLength);
	let bin = '';
	for (const b of bytes) bin += String.fromCharCode(b);
	return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

/** Whether this browser can use passkeys and security keys on this page. */
export function webauthnSupported(): boolean {
	return (
		typeof window !== 'undefined' &&
		window.isSecureContext &&
		typeof window.PublicKeyCredential === 'function' &&
		!!navigator.credentials
	);
}

function str(v: unknown): string {
	if (typeof v !== 'string') throw new WebAuthnClientError('invalid');
	return v;
}

function descriptors(list: unknown): PublicKeyCredentialDescriptor[] | undefined {
	if (!Array.isArray(list)) return undefined;
	return list.map((d: Json) => ({
		...(d as object),
		type: 'public-key',
		id: fromBase64url(str(d.id))
	})) as PublicKeyCredentialDescriptor[];
}

function creationOptions(o: Json): PublicKeyCredentialCreationOptions {
	const user = (o.user ?? {}) as Json;
	return {
		...(o as object),
		challenge: fromBase64url(str(o.challenge)),
		user: { ...(user as object), id: fromBase64url(str(user.id)) },
		excludeCredentials: descriptors(o.excludeCredentials)
	} as PublicKeyCredentialCreationOptions;
}

function requestOptions(o: Json): PublicKeyCredentialRequestOptions {
	return {
		...(o as object),
		challenge: fromBase64url(str(o.challenge)),
		allowCredentials: descriptors(o.allowCredentials)
	} as PublicKeyCredentialRequestOptions;
}

function credentialJson(cred: PublicKeyCredential): Json {
	const r = cred.response;
	let response: Json;
	if ('attestationObject' in r) {
		const att = r as AuthenticatorAttestationResponse;
		response = {
			clientDataJSON: toBase64url(att.clientDataJSON),
			attestationObject: toBase64url(att.attestationObject),
			transports: typeof att.getTransports === 'function' ? att.getTransports() : undefined
		};
	} else {
		const as = r as AuthenticatorAssertionResponse;
		response = {
			clientDataJSON: toBase64url(as.clientDataJSON),
			authenticatorData: toBase64url(as.authenticatorData),
			signature: toBase64url(as.signature),
			userHandle: as.userHandle ? toBase64url(as.userHandle) : undefined
		};
	}
	return {
		id: cred.id,
		rawId: toBase64url(cred.rawId),
		type: cred.type,
		authenticatorAttachment: cred.authenticatorAttachment ?? undefined,
		clientExtensionResults: cred.getClientExtensionResults(),
		response
	};
}

/** A WebAuthn ceremony failed in the browser (cancelled, unsupported, …). */
export class WebAuthnClientError extends Error {
	constructor(readonly kind: 'cancelled' | 'unsupported' | 'exists' | 'security' | 'invalid') {
		super(kind);
		this.name = 'WebAuthnClientError';
	}
}

function mapDomError(err: unknown): never {
	if (err instanceof DOMException) {
		if (err.name === 'NotAllowedError' || err.name === 'AbortError')
			throw new WebAuthnClientError('cancelled');
		if (err.name === 'InvalidStateError') throw new WebAuthnClientError('exists');
		if (err.name === 'SecurityError') throw new WebAuthnClientError('security');
		if (err.name === 'NotSupportedError') throw new WebAuthnClientError('unsupported');
	}
	throw err;
}

/** Runs navigator.credentials.create() with server options; returns the credential as JSON. */
export async function createCredential(publicKey: Json): Promise<Json> {
	if (!webauthnSupported()) throw new WebAuthnClientError('unsupported');
	let cred: Credential | null;
	try {
		cred = await navigator.credentials.create({ publicKey: creationOptions(publicKey) });
	} catch (err) {
		mapDomError(err);
	}
	if (!cred) throw new WebAuthnClientError('cancelled');
	return credentialJson(cred as PublicKeyCredential);
}

/** Runs navigator.credentials.get() with server options; returns the assertion as JSON. */
export async function getAssertion(publicKey: Json): Promise<Json> {
	if (!webauthnSupported()) throw new WebAuthnClientError('unsupported');
	let cred: Credential | null;
	try {
		cred = await navigator.credentials.get({ publicKey: requestOptions(publicKey) });
	} catch (err) {
		mapDomError(err);
	}
	if (!cred) throw new WebAuthnClientError('cancelled');
	return credentialJson(cred as PublicKeyCredential);
}

/** User-facing text for errors of WebAuthn ceremonies, browser- or server-side. */
export function webauthnErrorMessage(err: unknown): string | undefined {
	if (err instanceof WebAuthnClientError) {
		switch (err.kind) {
			case 'cancelled':
				return m.webauthn_cancelled();
			case 'unsupported':
				return m.webauthn_unsupported();
			case 'exists':
				return m.webauthn_exists();
			case 'security':
				return m.webauthn_security();
			case 'invalid':
				return m.webauthn_invalid();
		}
	}
	if (err instanceof ApiFailure && err.code === 'webauthn_unavailable') {
		return m.webauthn_unavailable();
	}
	return undefined;
}
