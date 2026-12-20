import { page } from '$app/state';
import { goto } from '$app/navigation';

// SvelteKit keeps the original route in page.url during shallow navigation.
export function selection() {
  return (page.shallow?.url ?? page.url).searchParams;
}

export function choose(patch, { reset = false, replace = false } = {}) {
  const url = new URL(page.shallow?.url ?? page.url);
  if (reset) url.search = '';
  for (const [key, value] of Object.entries(patch)) {
    if (value) url.searchParams.set(key, value);
    else url.searchParams.delete(key);
  }
  if (url.href === window.location.href) return Promise.resolve();
  return goto(url, { shallow: true, replace });
}
