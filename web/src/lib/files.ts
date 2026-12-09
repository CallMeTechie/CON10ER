/**
 * File browser API for containers and volumes. JSON endpoints go through the typed client;
 * downloads are plain links and uploads use XMLHttpRequest for progress events.
 */
import {
	API_BASE,
	ApiFailure,
	api,
	call,
	type ApiError,
	type FileContent,
	type FileEntry,
	type FileListing
} from '#lib/api/client.ts';
import type { EditorLanguage } from '#lib/codemirror.ts';
import { m } from '#lib/i18n.ts';

export interface FileTarget {
	kind: 'container' | 'volume';
	envId: string;
	/** Container ID or name, or volume name. */
	id: string;
}

function cpath(t: FileTarget) {
	return { envId: t.envId, containerId: t.id };
}

function vpath(t: FileTarget) {
	return { envId: t.envId, volumeName: t.id };
}

export function listFiles(t: FileTarget, path: string, limit?: number): Promise<FileListing> {
	const query = { path, limit };
	return t.kind === 'container'
		? call(
				api.GET('/environments/{envId}/containers/{containerId}/files', {
					params: { path: cpath(t), query }
				})
			)
		: call(
				api.GET('/environments/{envId}/volumes/{volumeName}/files', {
					params: { path: vpath(t), query }
				})
			);
}

export function readFile(t: FileTarget, path: string): Promise<FileContent> {
	const query = { path };
	return t.kind === 'container'
		? call(
				api.GET('/environments/{envId}/containers/{containerId}/files/content', {
					params: { path: cpath(t), query }
				})
			)
		: call(
				api.GET('/environments/{envId}/volumes/{volumeName}/files/content', {
					params: { path: vpath(t), query }
				})
			);
}

export function writeFile(t: FileTarget, path: string, content: string): Promise<FileEntry> {
	const body = { path, content };
	return t.kind === 'container'
		? call(
				api.PUT('/environments/{envId}/containers/{containerId}/files/content', {
					params: { path: cpath(t) },
					body
				})
			)
		: call(
				api.PUT('/environments/{envId}/volumes/{volumeName}/files/content', {
					params: { path: vpath(t) },
					body
				})
			);
}

export function makeDirectory(t: FileTarget, path: string): Promise<FileEntry> {
	const body = { path };
	return t.kind === 'container'
		? call(
				api.POST('/environments/{envId}/containers/{containerId}/files/mkdir', {
					params: { path: cpath(t) },
					body
				})
			)
		: call(
				api.POST('/environments/{envId}/volumes/{volumeName}/files/mkdir', {
					params: { path: vpath(t) },
					body
				})
			);
}

export function deleteFile(t: FileTarget, path: string): Promise<unknown> {
	const query = { path };
	return t.kind === 'container'
		? call(
				api.DELETE('/environments/{envId}/containers/{containerId}/files', {
					params: { path: cpath(t), query }
				})
			)
		: call(
				api.DELETE('/environments/{envId}/volumes/{volumeName}/files', {
					params: { path: vpath(t), query }
				})
			);
}

export function renameFile(t: FileTarget, from: string, to: string): Promise<FileEntry> {
	const body = { from, to };
	return t.kind === 'container'
		? call(
				api.POST('/environments/{envId}/containers/{containerId}/files/rename', {
					params: { path: cpath(t) },
					body
				})
			)
		: call(
				api.POST('/environments/{envId}/volumes/{volumeName}/files/rename', {
					params: { path: vpath(t) },
					body
				})
			);
}

function filesBase(t: FileTarget): string {
	const kind = t.kind === 'container' ? 'containers' : 'volumes';
	return `${API_BASE}/environments/${encodeURIComponent(t.envId)}/${kind}/${encodeURIComponent(t.id)}/files`;
}

/** URL that streams a file, or a directory as .tar.gz (audited by the server). */
export function downloadUrl(t: FileTarget, path: string): string {
	return `${filesBase(t)}/download?path=${encodeURIComponent(path)}`;
}

/** Starts a download through a temporary link, so the browser streams it to disk. */
export function startDownload(t: FileTarget, path: string) {
	const a = document.createElement('a');
	a.href = downloadUrl(t, path);
	a.download = '';
	a.className = 'hidden';
	document.body.append(a);
	a.click();
	a.remove();
}

/**
 * Uploads files into directory `dir`. Each file's size is announced first, so the server can
 * stream it without spooling twice. `onProgress` receives the bytes sent so far.
 */
export function uploadFiles(
	t: FileTarget,
	dir: string,
	files: File[],
	onProgress: (loaded: number, total: number) => void,
	signal?: AbortSignal
): Promise<FileEntry[]> {
	const form = new FormData();
	for (const f of files) {
		form.append('size', String(f.size));
		form.append('file', f, f.name);
	}
	return new Promise((resolve, reject) => {
		const xhr = new XMLHttpRequest();
		xhr.open('POST', `${filesBase(t)}/upload?path=${encodeURIComponent(dir)}`);
		xhr.responseType = 'json';
		xhr.upload.onprogress = (e) => {
			if (e.lengthComputable) onProgress(e.loaded, e.total);
		};
		xhr.onload = () => {
			const body = xhr.response as { uploaded?: FileEntry[] } | ApiError | null;
			if (xhr.status === 200 && body && 'uploaded' in body) {
				resolve(body.uploaded ?? []);
				return;
			}
			const msg =
				body && 'message' in body && typeof body.message === 'string'
					? body.message
					: m.error_generic({ status: xhr.status });
			reject(new ApiFailure(msg, xhr.status, body && 'code' in body ? body.code : undefined));
		};
		xhr.onerror = () => reject(new ApiFailure(m.error_network(), 0, 'network'));
		xhr.onabort = () => reject(new ApiFailure(m.files_upload_aborted(), 0, 'aborted'));
		signal?.addEventListener('abort', () => xhr.abort(), { once: true });
		xhr.send(form);
	});
}

/** Joins a directory and a name. */
export function joinPath(dir: string, name: string): string {
	return dir === '/' ? `/${name}` : `${dir}/${name}`;
}

/** Parent directory of an absolute path. */
export function parentPath(path: string): string {
	const i = path.lastIndexOf('/');
	return i <= 0 ? '/' : path.slice(0, i);
}

/** Normalises user input to an absolute path without trailing slash. */
export function normalizePath(input: string): string {
	const parts: string[] = [];
	for (const seg of input.trim().split('/')) {
		if (!seg || seg === '.') continue;
		if (seg === '..') parts.pop();
		else parts.push(seg);
	}
	return '/' + parts.join('/');
}

/** Breadcrumb segments of a path: the root and every directory below it. */
export function pathSegments(path: string): { name: string; path: string }[] {
	const out = [{ name: '/', path: '/' }];
	let cur = '';
	for (const seg of path.split('/').filter(Boolean)) {
		cur += '/' + seg;
		out.push({ name: seg, path: cur });
	}
	return out;
}

/** Checks a single file or directory name; returns an error text or undefined. */
export function nameError(name: string): string | undefined {
	const n = name.trim();
	if (!n) return m.files_name_required();
	if (n === '.' || n === '..' || n.includes('/') || n.includes('\0')) return m.files_name_invalid();
	if (n.length > 255) return m.files_name_too_long();
	return undefined;
}

/** Editor language by file name. */
export function languageFor(name: string): EditorLanguage {
	const lower = name.toLowerCase();
	if (lower.endsWith('.yaml') || lower.endsWith('.yml')) return 'yaml';
	if (lower.endsWith('.json')) return 'json';
	return 'text';
}
