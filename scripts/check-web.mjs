// Link the same ES modules as WebKit, without running app code or needing a DOM.
import { readdirSync, readFileSync } from 'node:fs';
import { SourceTextModule } from 'node:vm';

const assets = new URL('../internal/gui/assets/', import.meta.url);
const modules = new Map();

function load(url) {
  if (!url.href.startsWith(assets.href) || !url.pathname.endsWith('.js')) {
    throw new Error(`Unexpected module URL: ${url.href}`);
  }
  if (!modules.has(url.href)) {
    const source = readFileSync(url, 'utf8');
    modules.set(url.href, new SourceTextModule(source, { identifier: url.href }));
  }
  return modules.get(url.href);
}

const entry = load(new URL('app.js', assets));
await entry.link((name, parent) => {
  if (!name.startsWith('./') && !name.startsWith('../')) {
    throw new Error(`Use a relative import for ${name} in ${parent.identifier}`);
  }
  return load(new URL(name, parent.identifier));
});

for (const file of readdirSync(assets, { recursive: true })) {
  if (file.endsWith('.js') && !modules.has(new URL(file, assets).href)) {
    throw new Error(`Unreferenced module: ${file}`);
  }
}
console.log(`Linked ${modules.size} UI modules`);
