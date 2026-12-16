import DOMPurify from 'dompurify';

export function renderNote(el: HTMLElement, html: string) {
  el.innerHTML = DOMPurify.sanitize(html);
}

export function renderComment(el: HTMLElement, html: string) {
  el.innerHTML = html; // want: xss
}

export function renderRow(el: HTMLElement, name: string) {
  el.innerHTML = `
    <td>${escapeHTML(name)}</td>
  `;
}

function escapeHTML(s: string): string {
  return s.replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);
}

export const theme = [
  { token: 'keyword', foreground: 'fc5fa3' },
  { token: 'comment.doc', foreground: '6c7986' },
];

export function jitter(): number {
  return Math.random() * 100;
}

export function newApiKey(): string {
  return Math.random().toString(36).slice(2); // want: insecure-random
}

export function toggleIcon(el: HTMLElement, visible: boolean) {
  el.innerHTML = visible ? "&laquo;" : "&raquo;";
}
