<script lang="ts">
	import { untrack } from 'svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import type { CodeEditorHandle, EditorIssue, EditorLanguage } from '#lib/codemirror.ts';
	import { errorMessage } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';

	let {
		doc,
		language,
		readOnly,
		label,
		onchange,
		onsave,
		oncursor,
		oncheck,
		frameless = false
	}: {
		/** Initial content; later changes go through `setDoc`. */
		doc: string;
		language: EditorLanguage;
		readOnly: boolean;
		label: string;
		onchange: (doc: string) => void;
		onsave: () => void;
		oncursor?: (line: number, column: number) => void;
		/** Mod-Enter. */
		oncheck?: () => void;
		/** Without own border and radius, for editors inside a card. */
		frameless?: boolean;
	} = $props();

	let host: HTMLDivElement | undefined = $state();
	let editor: CodeEditorHandle | undefined = $state();
	let failure = $state('');
	let pendingIssues: EditorIssue[] = [];
	let pendingDoc: string | undefined;
	let pendingBaseline: string | undefined;

	// CodeMirror is loaded on first use; it stays out of the main bundle.
	$effect(() => {
		if (!host) return;
		const parent = host;
		// Created once; later prop changes go through setDoc/setReadOnly.
		const initial = untrack(() => ({ doc, language, readOnly, label }));
		let handle: CodeEditorHandle | undefined;
		let cancelled = false;
		import('#lib/codemirror.ts')
			.then(({ createCodeEditor }) => {
				if (cancelled) return;
				handle = createCodeEditor(parent, {
					...initial,
					doc: pendingDoc ?? initial.doc,
					onChange: (d) => onchange(d),
					onSave: () => onsave(),
					onCursor: (l, c) => oncursor?.(l, c),
					onCheck: oncheck ? () => oncheck?.() : undefined
				});
				handle.setIssues(pendingIssues);
				if (pendingBaseline != null) handle.setBaseline(pendingBaseline);
				editor = handle;
			})
			.catch((err) => (failure = errorMessage(err)));
		return () => {
			cancelled = true;
			handle?.destroy();
			editor = undefined;
		};
	});

	$effect(() => {
		editor?.setReadOnly(readOnly);
	});

	export function setDoc(text: string) {
		if (editor) editor.setDoc(text);
		else pendingDoc = text;
	}

	export function setIssues(issues: EditorIssue[]) {
		pendingIssues = issues;
		editor?.setIssues(issues);
	}

	export function setBaseline(text: string | undefined) {
		pendingBaseline = text;
		editor?.setBaseline(text);
	}

	/** Replaces the content as one undoable change. */
	export function replaceDoc(text: string) {
		if (editor) editor.replaceDoc(text);
		else pendingDoc = text;
	}

	export function gotoLine(line: number) {
		editor?.gotoLine(line);
	}

	export function openSearch() {
		editor?.openSearch();
	}

	/** Highlights lines for a moment (changed by the assistant, 0.8.0). */
	export function flashLines(lines: number[]) {
		editor?.flashLines(lines);
	}

	export function focus() {
		editor?.focus();
	}
</script>

{#if failure}
	<Notice kind="error" title={m.editor_load_failed()}>{failure}</Notice>
{/if}
<div
	class="relative overflow-hidden bg-card {frameless
		? 'h-[min(70vh,720px)] min-h-[28rem] focus-within:outline-2 focus-within:-outline-offset-2 focus-within:outline-brand-blue'
		: 'h-[min(65vh,640px)] min-h-80 rounded-lg border border-line focus-within:outline-2 focus-within:outline-brand-blue'}"
>
	{#if !editor && !failure}
		<div class="absolute inset-0 grid place-items-center">
			<Spinner label={m.editor_loading()} />
		</div>
	{/if}
	<div bind:this={host} class="h-full"></div>
</div>
