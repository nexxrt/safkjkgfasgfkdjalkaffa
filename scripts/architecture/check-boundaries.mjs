import { readFileSync, readdirSync, existsSync, statSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { createRequire } from 'node:module';
import { execFileSync } from 'node:child_process';

const here = path.dirname(fileURLToPath(import.meta.url));
export const root = path.resolve(here, '../..');
const require = createRequire(path.join(root, 'web/package.json'));
// Next's locked distribution supplies a TS/TSX parser; no new dependencies.
const { parse } = require('next/dist/compiled/babel/parser');
const policy = JSON.parse(readFileSync(path.join(here, 'boundaries.json'), 'utf8'));
const posix = p => p.split(path.sep).join('/');
const sourcePattern = /\.[cm]?[jt]sx?$/;
const testPattern = /(?:\.(?:test|spec)\.[cm]?[jt]sx?$|\/__(?:tests|mocks)__\/)/;

export function owner(p) {
  for (const [prefix, id] of Object.entries(policy.legacyModules)) {
    if (p === prefix || (prefix.endsWith('/') && p.startsWith(prefix))) return `module:${id}`;
    if (prefix.endsWith('/') && p === prefix.slice(0, -1)) return `module:${id}`;
  }
  const pkg = p.match(/^(?:server\/modules|web\/src\/features|plugins\/packages)\/([^/]+)(?:\/|$)/);
  if (pkg) return `module:${pkg[1]}`;
  if (p === 'web/src/module-sdk/version-display.ts' || p.startsWith('plugins/sdk/') || p === 'server/pkg/moduleapi/v2' || p.startsWith('server/pkg/moduleapi/v2/')) return 'sdk';
  if (p.startsWith('server/') || p.startsWith('web/src/')) return 'core';
  return 'other';
}
export function violation(source, target) {
  // Narrow, explicit transitional product assembly edge. Do not expand this
  // into a general Core-to-module exemption. Independent extraction must retire it.
  const widgetAssembly = 'web/src/composition/official-widgets.tsx';
  if (target === widgetAssembly) return source !== 'web/src/app/page.tsx';
  if (source === widgetAssembly && target === 'web/src/components/TamagotchiPet.tsx') return false;
  const a = owner(source), b = owner(target);
  return (a === 'core' && b.startsWith('module:')) ||
    (a.startsWith('module:') && (b === 'core' || (b.startsWith('module:') && a !== b))) ||
    (a === 'sdk' && (b === 'core' || b.startsWith('module:')));
}
export function imports(code, file) {
  let tree;
  try { tree = parse(code, { sourceType: 'unambiguous', plugins: ['typescript', 'jsx'], createImportExpressions: true }); }
  catch (e) { throw new Error(`${file}: ${e.message}`); }
  const result = [];
  const literal = node => node?.type === 'StringLiteral' ? node.value : undefined;
  const visit = n => {
    if (!n || typeof n !== 'object') return;
    if (['ImportDeclaration','ExportNamedDeclaration','ExportAllDeclaration','ImportExpression'].includes(n.type)) {
      const spec = literal(n.source); if (spec !== undefined) result.push(spec);
    } else if (n.type === 'TSImportType') {
      const spec = literal(n.argument) ?? literal(n.source); if (spec !== undefined) result.push(spec);
    } else if (n.type === 'TSExternalModuleReference') {
      const spec = literal(n.expression); if (spec !== undefined) result.push(spec);
    } else if (n.type === 'CallExpression' && (n.callee.type === 'Import' || (n.callee.type === 'Identifier' && n.callee.name === 'require'))) {
      const spec = literal(n.arguments[0]); if (spec !== undefined) result.push(spec);
    }
    for (const [key, val] of Object.entries(n)) {
      if (['loc','start','end','comments','leadingComments','trailingComments','innerComments','extra','tokens'].includes(key)) continue;
      if (Array.isArray(val)) val.forEach(visit); else visit(val);
    }
  };
  try { visit(tree); } catch (e) { throw new Error(`${file}: ${e.message}`); }
  return result;
}
function* walk(dir) {
  if (!existsSync(dir)) return;
  for (const item of readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir,item.name);
    if (item.isDirectory() && !['node_modules','dist','vendor','.next'].includes(item.name) && !item.name.startsWith('.')) yield* walk(p);
    else if (item.isFile() && sourcePattern.test(p) && !testPattern.test(posix(p))) yield p;
  }
}
export function resolveLocal(source, spec, repo = root) {
  const stem = spec.startsWith('@/') ? path.join(repo,'web/src',spec.slice(2)) : spec.startsWith('.') ? path.resolve(repo,path.dirname(source),spec) : null;
  if (!stem) return null;
  const base = stem.replace(/\.[cm]?js$/, '');
  const candidates = [stem, ...['.ts','.tsx','.js','.jsx','.mts','.cts','.mjs','.cjs'].map(e => base+e), ...['.ts','.tsx','.js','.jsx','.mts','.cts','.mjs','.cjs'].map(e=>path.join(stem,'index'+e))];
  for (const p of candidates) if (existsSync(p) && statSync(p).isFile()) return posix(path.relative(repo,p));
  return null; // Non-source assets and unresolved imports are handled by the product build/typecheck.
}
export function scan(repo = root) {
  const edges = JSON.parse(execFileSync('go', ['run', path.join(here,'go-imports.go'),repo], { cwd: repo, encoding:'utf8' }));
  for (const folder of ['web/src','plugins/sdk','plugins/packages']) for (const f of walk(path.join(repo,folder))) {
    const source = posix(path.relative(repo,f));
    for (const spec of imports(readFileSync(f,'utf8'), source)) {
      const target = resolveLocal(source,spec,repo);
      if (target) edges.push({source,target});
    }
  }
  return [...new Set(edges.filter(e => violation(e.source,e.target)).map(e => `${e.source} -> ${e.target}`))].sort();
}
export function compare(actual, baseline) {
  const allowed = new Set(baseline), found = new Set(actual);
  return { added: actual.filter(x=>!allowed.has(x)), stale: baseline.filter(x=>!found.has(x)) };
}
if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const actual = scan();
  const baseline = JSON.parse(readFileSync(path.join(here,'legacy-imports.json'),'utf8'));
  const {added,stale} = compare(actual,baseline);
  // After the initial landing, exceptions are a ratchet against the PR base.
  const base = process.env.ARCHITECTURE_BASE_SHA;
  if (base) {
    if (!/^[a-f0-9]{40}$/.test(base)) throw new Error('Invalid architecture base SHA');
    const names = execFileSync('git',['ls-tree','--name-only',base,'scripts/architecture/legacy-imports.json'],{cwd:root,encoding:'utf8'}).trim();
    if (names) {
      const previous = JSON.parse(execFileSync('git',['show',`${base}:scripts/architecture/legacy-imports.json`],{cwd:root,encoding:'utf8'}));
      for (const edge of compare(baseline,previous).added) {
        console.error(`Legacy baseline may not grow: ${edge}`);
        process.exitCode = 1;
      }
    }
  }
  if (added.length || stale.length) {
    for (const edge of added) console.error(`NEW forbidden dependency: ${edge}`);
    for (const edge of stale) console.error(`Remove obsolete exception: ${edge}`);
    process.exitCode = 1;
  } else if (!process.exitCode) console.log(`Architecture import guard: ${actual.length} existing legacy exceptions, zero new or stale edges; one explicitly scoped transitional widget assembly edge allowed.`);
}
