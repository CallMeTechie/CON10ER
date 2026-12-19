/** Offers `text` as a file download (no server round trip). */
export function downloadText(fileName: string, text: string) {
	downloadBlob(fileName, new Blob([text], { type: 'text/plain;charset=utf-8' }));
}

/** Offers a blob (e.g. an export fetched from the server) as a file download. */
export function downloadBlob(fileName: string, blob: Blob) {
	const url = URL.createObjectURL(blob);
	const a = document.createElement('a');
	a.href = url;
	a.download = fileName;
	a.className = 'hidden';
	document.body.append(a);
	a.click();
	a.remove();
	setTimeout(() => URL.revokeObjectURL(url), 1000);
}
