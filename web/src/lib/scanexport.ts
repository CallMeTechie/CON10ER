/**
 * Export of a scan result (0.7.2): Markdown for developers and AI assistants, JSON, CSV and
 * SARIF 2.1.0, rendered by the server (`GET /scans/{scanId}/export`, audited).
 */
import { api, call } from '#lib/api/client.ts';
import { downloadBlob } from '#lib/download.ts';
import { getLocale } from '#lib/i18n.ts';
import type { Severity } from '#lib/jobs.ts';

export type ScanExportFormat = 'md' | 'json' | 'csv' | 'sarif';

/** Formats in menu order. */
export const SCAN_EXPORT_FORMATS: ScanExportFormat[] = ['md', 'json', 'csv', 'sarif'];

/** Selection of the findings; an empty filter exports every finding. */
export interface ScanExportFilter {
	severity?: Severity;
	fixable?: boolean;
	q?: string;
}

function query(format: ScanExportFormat, filter: ScanExportFilter) {
	return {
		format,
		lang: getLocale() === 'en' ? ('en' as const) : ('de' as const),
		severity: filter.severity,
		fixable: filter.fixable || undefined,
		q: filter.q || undefined
	};
}

/** File name of a Content-Disposition header (plain filename="…" part). */
export function attachmentName(header: string | null, fallback: string): string {
	const match = /filename="([^"]+)"/.exec(header ?? '');
	return match?.[1] ?? fallback;
}

/** Fetches an export and offers it as a download. */
export async function downloadScanExport(
	scanId: string,
	format: ScanExportFormat,
	filter: ScanExportFilter
): Promise<string> {
	let name = `scan-${scanId}.${format}`;
	const blob = await call(
		api
			.GET('/scans/{scanId}/export', {
				params: { path: { scanId }, query: query(format, filter) },
				parseAs: 'blob'
			})
			.then((r) => {
				name = attachmentName(r.response.headers.get('Content-Disposition'), name);
				return r;
			})
	);
	downloadBlob(name, blob as Blob);
	return name;
}

/** The Markdown export as text (for the clipboard). */
export async function scanMarkdown(scanId: string, filter: ScanExportFilter): Promise<string> {
	const text = await call(
		api.GET('/scans/{scanId}/export', {
			params: { path: { scanId }, query: query('md', filter) },
			parseAs: 'text'
		})
	);
	return text as string;
}

/**
 * Copies the Markdown export to the clipboard. The text is fetched first; ClipboardItem with a
 * promise keeps the user gesture alive in browsers that require it (Safari).
 */
export async function copyScanMarkdown(scanId: string, filter: ScanExportFilter): Promise<void> {
	const text = scanMarkdown(scanId, filter);
	if (typeof ClipboardItem !== 'undefined' && navigator.clipboard?.write) {
		try {
			await navigator.clipboard.write([
				new ClipboardItem({
					'text/plain': text.then((t) => new Blob([t], { type: 'text/plain' }))
				})
			]);
			return;
		} catch (err) {
			// A failed fetch is reported as such, not as a clipboard problem.
			await text;
			if (!(err instanceof DOMException)) throw err;
		}
	}
	await navigator.clipboard.writeText(await text);
}
