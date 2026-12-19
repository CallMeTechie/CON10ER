/**
 * CodeMirror 6 set-up for the stack and file editors. Loaded on demand (dynamic import), so the
 * editor code is not part of the main bundle.
 *
 * CSP note: CodeMirror injects its styles through `style-mod`. In a normal document that is a
 * <style> element, which the app's policy (`style-src 'self'`) blocks. Inside a shadow root
 * style-mod uses a constructable stylesheet (`adoptedStyleSheets`) instead, and those are not
 * subject to `style-src`. So the editor lives in a shadow root of its host element and the
 * policy needs no exception. CSS custom properties (fonts) and @font-face rules of the page
 * still apply inside the shadow tree.
 */
import { basicSetup } from 'codemirror';
import { indentWithTab } from '@codemirror/commands';
import { json } from '@codemirror/lang-json';
import { yaml } from '@codemirror/lang-yaml';
import { HighlightStyle, indentUnit, syntaxHighlighting } from '@codemirror/language';
import { lintGutter, setDiagnostics, type Diagnostic } from '@codemirror/lint';
import { openSearchPanel } from '@codemirror/search';
import {
	Compartment,
	EditorSelection,
	EditorState,
	RangeSetBuilder,
	StateEffect,
	StateField,
	type Extension,
	type Text
} from '@codemirror/state';
import { Decoration, EditorView, WidgetType, keymap, type DecorationSet } from '@codemirror/view';
import { tags } from '@lezer/highlight';
import { diffLines } from 'diff';
import { getLocale, m } from '#lib/i18n.ts';

export interface EditorIssue {
	line: number;
	severity: 'error' | 'warning';
	message: string;
}

/** Syntax highlighting of the editor. */
export type EditorLanguage = 'yaml' | 'json' | 'text';

export interface CodeEditorOptions {
	doc: string;
	language: EditorLanguage;
	readOnly: boolean;
	/** Accessible name of the editing area. */
	label: string;
	onChange: (doc: string) => void;
	onSave: () => void;
	/** Cursor position (1-based line and column) after every move. */
	onCursor?: (line: number, column: number) => void;
	/** Mod-Enter. */
	onCheck?: () => void;
}

export interface CodeEditorHandle {
	getDoc(): string;
	/** Replaces the content and clears the undo history (e.g. after reloading). */
	setDoc(doc: string): void;
	setIssues(issues: EditorIssue[]): void;
	/** Highlights changes against this text (added green, removed red and struck through). */
	setBaseline(text: string | undefined): void;
	/** Replaces the content as one undoable change (e.g. formatting). */
	replaceDoc(doc: string): void;
	gotoLine(line: number): void;
	openSearch(): void;
	setReadOnly(readOnly: boolean): void;
	/** Highlights lines for a moment (changed by the assistant) and scrolls to the first. */
	flashLines(lines: number[], ms?: number): void;
	focus(): void;
	destroy(): void;
}

/** German texts for CodeMirror's own UI (search panel, lint gutter, folding). */
function phrases(): Extension {
	if (getLocale() !== 'de') return [];
	return EditorState.phrases.of({
		Find: m.cm_find(),
		Replace: m.cm_replace(),
		next: m.cm_next(),
		previous: m.cm_previous(),
		all: m.cm_all(),
		'match case': m.cm_match_case(),
		regexp: m.cm_regexp(),
		'by word': m.cm_by_word(),
		replace: m.cm_replace_one(),
		'replace all': m.cm_replace_all(),
		close: m.common_close(),
		'current match': m.cm_current_match(),
		'on line': m.cm_on_line(),
		'replaced match on line $': m.cm_replaced_on_line(),
		'replaced $ matches': m.cm_replaced_matches(),
		'Go to line': m.cm_goto_line(),
		go: m.cm_go(),
		Diagnostics: m.cm_diagnostics(),
		'No diagnostics': m.cm_no_diagnostics(),
		'Folded lines': m.cm_folded_lines(),
		'Unfolded lines': m.cm_unfolded_lines(),
		to: m.cm_to(),
		'folded code': m.cm_folded_code(),
		unfold: m.cm_unfold(),
		'Fold line': m.cm_fold_line(),
		'Unfold line': m.cm_unfold_line(),
		'Control character': m.cm_control_character()
	});
}

const theme = EditorView.theme({
	'&': { height: '100%', fontSize: '13px', backgroundColor: '#ffffff' },
	'&.cm-focused': { outline: 'none' },
	'.cm-scroller': { fontFamily: 'var(--font-mono)', lineHeight: '1.85' },
	'.cm-content': { padding: '12px 0' },
	'.cm-line': { padding: '0 14px' },
	'.cm-gutters': {
		backgroundColor: '#f8fafc',
		color: '#94a3b8',
		borderRight: '1px solid #eef1f6'
	},
	'.cm-lineNumbers .cm-gutterElement': { padding: '0 10px 0 14px', minWidth: '28px' },
	'.cm-activeLine': { backgroundColor: '#f3f7fe' },
	'.cm-activeLineGutter': { backgroundColor: '#eaf1fc', color: '#101828' },
	// The current line is only marked while the editor has the focus.
	'&:not(.cm-focused) .cm-activeLine, &:not(.cm-focused) .cm-activeLineGutter': {
		backgroundColor: 'transparent',
		color: 'inherit'
	},
	// Fold markers appear when the pointer is over the gutter.
	'.cm-foldGutter .cm-gutterElement': { opacity: '0', transition: 'opacity 120ms' },
	'.cm-gutters:hover .cm-foldGutter .cm-gutterElement': { opacity: '1' },
	'.cm-panels': { backgroundColor: '#f8fafc', color: '#101828' },
	'.cm-panels.cm-panels-top': { borderBottom: '1px solid #e4e8f0' },
	'.cm-panels.cm-panels-bottom': { borderTop: '1px solid #e4e8f0' },
	'.cm-panel.cm-search': {
		fontFamily: 'var(--font-sans)',
		fontSize: '13px',
		padding: '6px 28px 6px 8px'
	},
	'.cm-panel.cm-search label': { fontSize: '13px' },
	'.cm-panel.cm-search [name=close]': { fontSize: '18px', right: '8px' },
	'.cm-textfield': {
		fontSize: '13px',
		border: '1px solid #c9d4e8',
		borderRadius: '6px',
		padding: '3px 8px',
		backgroundColor: '#ffffff'
	},
	'.cm-button': {
		fontSize: '13px',
		padding: '3px 10px',
		backgroundImage: 'none',
		backgroundColor: '#ffffff',
		border: '1px solid #c9d4e8',
		borderRadius: '6px',
		color: '#1f4b99',
		fontWeight: '600'
	},
	'.cm-tooltip': { fontFamily: 'var(--font-sans)', fontSize: '13px' },
	'.cm-selectionMatch': { backgroundColor: '#dbeafe' },
	'.cm-diff-add': { backgroundColor: '#e6faf6' },
	'.cm-diff-del': { backgroundColor: '#fdecec', padding: '0 14px' },
	'.cm-diff-del-line': { color: '#b91c1c', textDecoration: 'line-through', whiteSpace: 'pre' },
	'.cm-warn-line': { backgroundColor: '#fffaf0' },
	// Lines the assistant just changed (0.8.0), shown for a few seconds.
	'.cm-assistant-line': {
		backgroundColor: '#ecfdf3',
		boxShadow: 'inset 3px 0 0 #16a34a, inset 0 0 0 2px #16a34a'
	}
});

/** Colours of the design (keys blue, values teal, comments grey). */
const highlight = HighlightStyle.define([
	{ tag: [tags.definition(tags.propertyName), tags.propertyName], color: '#1f4b99' },
	{ tag: [tags.string, tags.content, tags.number, tags.bool, tags.atom], color: '#0f766e' },
	{ tag: [tags.lineComment, tags.comment], color: '#94a3b8' },
	{ tag: [tags.meta, tags.keyword], color: '#4b5568' }
]);

// Diff against a baseline ------------------------------------------------------------------

const setBaselineEffect = StateEffect.define<string | null>();

class RemovedLines extends WidgetType {
	constructor(readonly lines: string[]) {
		super();
	}
	eq(other: RemovedLines) {
		return other.lines.join('\n') === this.lines.join('\n');
	}
	toDOM() {
		const box = document.createElement('div');
		box.className = 'cm-diff-del';
		box.setAttribute('aria-label', m.stk_cm_removed_lines({ count: this.lines.length }));
		for (const l of this.lines) {
			const row = document.createElement('div');
			row.className = 'cm-diff-del-line';
			row.textContent = l || ' ';
			box.append(row);
		}
		return box;
	}
	ignoreEvent() {
		return true;
	}
}

const addedLine = Decoration.line({ class: 'cm-diff-add' });

function diffDecorations(baseline: string, doc: Text): DecorationSet {
	const builder = new RangeSetBuilder<Decoration>();
	const current = doc.toString();
	if (baseline === current) return Decoration.none;
	let line = 1;
	for (const part of diffLines(baseline, current)) {
		const lines = part.value.replace(/\n$/, '').split('\n');
		const n = part.count ?? lines.length;
		if (part.removed) {
			const at = line <= doc.lines ? doc.line(line).from : doc.length;
			builder.add(
				at,
				at,
				Decoration.widget({
					widget: new RemovedLines(lines),
					block: true,
					side: line <= doc.lines ? -1 : 1
				})
			);
			continue;
		}
		if (part.added) {
			for (let i = 0; i < n && line + i <= doc.lines; i++) {
				const l = doc.line(line + i);
				builder.add(l.from, l.from, addedLine);
			}
		}
		line += n;
	}
	return builder.finish();
}

const diffField = StateField.define<{ baseline: string | null; deco: DecorationSet }>({
	create: () => ({ baseline: null, deco: Decoration.none }),
	update(value, tr) {
		let baseline = value.baseline;
		for (const e of tr.effects) if (e.is(setBaselineEffect)) baseline = e.value;
		if (baseline === value.baseline && !tr.docChanged) return value;
		return {
			baseline,
			deco: baseline == null ? Decoration.none : diffDecorations(baseline, tr.state.doc)
		};
	},
	provide: (f) => EditorView.decorations.from(f, (v) => v.deco)
});

// Lines with warnings ----------------------------------------------------------------------

const setWarnLinesEffect = StateEffect.define<number[]>();
const warnLine = Decoration.line({ class: 'cm-warn-line' });

const warnField = StateField.define<DecorationSet>({
	create: () => Decoration.none,
	update(deco, tr) {
		deco = deco.map(tr.changes);
		for (const e of tr.effects) {
			if (!e.is(setWarnLinesEffect)) continue;
			const builder = new RangeSetBuilder<Decoration>();
			const doc = tr.state.doc;
			for (const n of [...new Set(e.value)].sort((a, b) => a - b)) {
				if (n >= 1 && n <= doc.lines) builder.add(doc.line(n).from, doc.line(n).from, warnLine);
			}
			deco = builder.finish();
		}
		return deco;
	},
	provide: (f) => EditorView.decorations.from(f)
});

// Lines the assistant changed --------------------------------------------------------------

const setFlashEffect = StateEffect.define<number[]>();
const flashLine = Decoration.line({ class: 'cm-assistant-line' });

const flashField = StateField.define<DecorationSet>({
	create: () => Decoration.none,
	update(deco, tr) {
		deco = deco.map(tr.changes);
		for (const e of tr.effects) {
			if (!e.is(setFlashEffect)) continue;
			const builder = new RangeSetBuilder<Decoration>();
			const doc = tr.state.doc;
			for (const n of [...new Set(e.value)].sort((a, b) => a - b)) {
				if (n >= 1 && n <= doc.lines) builder.add(doc.line(n).from, doc.line(n).from, flashLine);
			}
			deco = builder.finish();
		}
		return deco;
	},
	provide: (f) => EditorView.decorations.from(f)
});

/** Range of the value after "key:" on a line, else the whole line. */
function valueRange(text: string, from: number): { from: number; to: number } {
	const match = /^(\s*(?:-\s+)?[^\s:#][^:#]*:\s+)(\S.*?)\s*(?:#.*)?$/.exec(text);
	if (!match) return { from, to: from + text.length };
	const key = match[1] ?? '';
	return { from: from + key.length, to: from + key.length + (match[2] ?? '').length };
}

export function createCodeEditor(parent: HTMLElement, o: CodeEditorOptions): CodeEditorHandle {
	const readOnly = new Compartment();
	let isReadOnly = o.readOnly;
	const extensions = (): Extension[] => [
		basicSetup,
		// Tab indents; Escape followed by Tab leaves the editor (CodeMirror's focus escape).
		keymap.of([
			{
				key: 'Mod-s',
				preventDefault: true,
				run: () => {
					o.onSave();
					return true;
				}
			},
			{
				key: 'Mod-Enter',
				preventDefault: true,
				run: () => {
					if (!o.onCheck) return false;
					o.onCheck();
					return true;
				}
			},
			indentWithTab
		]),
		o.language === 'yaml' ? yaml() : o.language === 'json' ? json() : [],
		lintGutter(),
		phrases(),
		theme,
		syntaxHighlighting(highlight),
		indentUnit.of('  '),
		diffField,
		warnField,
		flashField,
		readOnly.of(EditorState.readOnly.of(isReadOnly)),
		EditorView.contentAttributes.of({ 'aria-label': o.label }),
		EditorView.updateListener.of((u) => {
			if (u.docChanged) o.onChange(u.state.doc.toString());
			if (o.onCursor && (u.docChanged || u.selectionSet)) {
				const head = u.state.selection.main.head;
				const line = u.state.doc.lineAt(head);
				o.onCursor(line.number, head - line.from + 1);
			}
		})
	];
	let baseline: string | null = null;

	const root = parent.shadowRoot ?? parent.attachShadow({ mode: 'open' });
	root.replaceChildren();
	const view = new EditorView({
		parent: root,
		root,
		state: EditorState.create({ doc: o.doc, extensions: extensions() })
	});

	return {
		getDoc: () => view.state.doc.toString(),
		setDoc(doc) {
			view.setState(EditorState.create({ doc, extensions: extensions() }));
			if (baseline != null) view.dispatch({ effects: setBaselineEffect.of(baseline) });
		},
		setIssues(issues) {
			const doc = view.state.doc;
			const placed = issues.filter((i) => i.line >= 1);
			const diagnostics: Diagnostic[] = placed.map((i) => {
				const line = doc.line(Math.min(i.line, doc.lines));
				const range =
					i.severity === 'warning'
						? valueRange(line.text, line.from)
						: { from: line.from, to: line.to };
				return { ...range, severity: i.severity, message: i.message };
			});
			view.dispatch(setDiagnostics(view.state, diagnostics));
			view.dispatch({
				effects: setWarnLinesEffect.of(
					placed.filter((i) => i.severity === 'warning').map((i) => Math.min(i.line, doc.lines))
				)
			});
		},
		setBaseline(text) {
			baseline = text ?? null;
			view.dispatch({ effects: setBaselineEffect.of(baseline) });
		},
		replaceDoc(doc) {
			// Only the changed middle part, so cursor and change marks elsewhere stay put.
			const cur = view.state.doc.toString();
			if (cur === doc) return;
			let start = 0;
			while (start < cur.length && start < doc.length && cur[start] === doc[start]) start++;
			let end = 0;
			while (
				end < cur.length - start &&
				end < doc.length - start &&
				cur[cur.length - 1 - end] === doc[doc.length - 1 - end]
			)
				end++;
			view.dispatch({
				changes: { from: start, to: cur.length - end, insert: doc.slice(start, doc.length - end) }
			});
		},
		gotoLine(n) {
			const doc = view.state.doc;
			const line = doc.line(Math.max(1, Math.min(n, doc.lines)));
			view.dispatch({
				selection: EditorSelection.cursor(line.from),
				effects: EditorView.scrollIntoView(line.from, { y: 'center' })
			});
			view.focus();
		},
		openSearch() {
			openSearchPanel(view);
		},
		setReadOnly(value) {
			isReadOnly = value;
			view.dispatch({ effects: readOnly.reconfigure(EditorState.readOnly.of(value)) });
		},
		flashLines(lines, ms = 6000) {
			const doc = view.state.doc;
			const first = lines.find((n) => n >= 1 && n <= doc.lines);
			view.dispatch({
				effects: [
					setFlashEffect.of(lines),
					...(first ? [EditorView.scrollIntoView(doc.line(first).from, { y: 'center' })] : [])
				]
			});
			setTimeout(() => view.dispatch({ effects: setFlashEffect.of([]) }), ms);
		},
		focus: () => view.focus(),
		destroy: () => view.destroy()
	};
}
