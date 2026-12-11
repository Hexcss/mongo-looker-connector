import spanish from './es.json';

export type Locale = 'en' | 'es';
const translations: Record<string, string> = spanish;
function preferred(): Locale {
  try {
    const saved = localStorage.getItem('mlc.locale');
    if (saved === 'en' || saved === 'es') return saved;
  } catch { /* Storage is optional in private sessions. */ }
  return /^es(?:-|$)/i.test(navigator.language) ? 'es' : 'en';
}
let current = preferred();
document.documentElement.lang = current;
export function getLocale(): Locale { return current; }
export function setLocale(locale: Locale) {
  current = locale;
  document.documentElement.lang = locale;
  try { localStorage.setItem('mlc.locale', locale); } catch { /* Use the session selection. */ }
}
export function t(source: string): string {
  if (current === 'en') return source;
  const key = source.trim();
  return Object.hasOwn(translations, key) ? source.replace(key, () => translations[key]) : source;
}
