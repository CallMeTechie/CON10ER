// Variables a stack's Compose file expects (analysed by the server) and
// where their values go: the "secret" or ".env" tab of the stack editor.
import type { StackVariable } from './api/client.ts';

export type { StackVariable };
export type VarPlace = 'secret' | 'env';

/** Variables without value that have no default. */
export function missingVariables(vars: readonly StackVariable[] | undefined): StackVariable[] {
	return (vars ?? []).filter((v) => v.status === 'missing');
}

/** Where the value of v goes: the user's choice, else the server's suggestion. */
export function placeOf(v: StackVariable, chosen: Record<string, VarPlace>): VarPlace {
	return chosen[v.name] ?? v.suggest;
}

/** Id of the input for v in the "expected by the Compose file" box. */
export function varInputId(name: string): string {
	return `expvar-${name}`;
}

/** Quotes a .env value when Compose would otherwise cut or change it. */
export function envValue(value: string): string {
	if (value === '' || /^[^\s#'"\\$]*$/.test(value)) return value;
	if (!value.includes("'") && !value.includes('\n')) return `'${value}'`;
	return `"${value.replace(/\\/g, '\\\\').replace(/"/g, '\\"').replace(/\n/g, '\\n')}"`;
}

/**
 * Sets NAME=value in a .env text: an existing line for the name is replaced
 * (e.g. an empty "NAME="), otherwise the line is appended at the end.
 */
export function envUpsert(src: string, name: string, value: string): string {
	const line = `${name}=${envValue(value)}`;
	const re = new RegExp(`^(\\s*(?:export\\s+)?)${name}\\s*=.*$`, 'm');
	if (re.test(src)) return src.replace(re, () => line);
	if (src === '') return line + '\n';
	return (src.endsWith('\n') ? src : src + '\n') + line + '\n';
}
