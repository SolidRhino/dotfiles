import { readFileSync } from 'node:fs';
import assert from 'node:assert/strict';
import test from 'node:test';
import vm from 'node:vm';

const presetsPath = new URL('../home/firefox/extension-settings.json', import.meta.url);
const helperPath = new URL('../home/firefox/restore-storage-sync.js', import.meta.url);
const load = () => ({ presets: JSON.parse(readFileSync(presetsPath)), helper: vm.runInThisContext(readFileSync(helperPath, 'utf8')) });

function fixture(id, data) {
  const state = structuredClone(data);
  let writes = 0;
  return {
    state,
    writes: () => writes,
    browser: { runtime: { id }, storage: { sync: {
      async get(keys) { return Object.fromEntries(keys.filter(key => key in state).map(key => [key, structuredClone(state[key])])); },
      async set(settings) { writes++; Object.assign(state, structuredClone(settings)); },
    } } },
  };
}

test('only the five verified public presets exist, with no identity or credential keys', () => {
  const { presets } = load();
  assert.deepEqual(Object.keys(presets).sort(), ['adaptive-tab-bar-colour','consent-o-matic','copy-as-markdown','dearrow','sponsorblock']);
  for (const { id, settings } of Object.values(presets)) {
    assert.ok(id && Object.keys(settings).length);
    assert.doesNotMatch(JSON.stringify(settings), /userID|license|token|password|channelOverrides|disabledPages/i);
  }
});

test('preview never writes; apply changes only declared keys and is idempotent', async () => {
  const { presets, helper } = load();
  for (const preset of Object.values(presets)) {
    const f = fixture(preset.id, { unrelated: 'private-test-placeholder' });
    assert.equal((await helper(f.browser, preset, false)).status, 'preview');
    assert.equal(f.writes(), 0);
    assert.equal((await helper(f.browser, preset, true)).status, 'applied');
    for (const [k,v] of Object.entries(preset.settings)) assert.deepEqual(f.state[k], v);
    assert.equal(f.state.unrelated, 'private-test-placeholder');
    assert.equal((await helper(f.browser, preset, true)).changed.length, 0);
    assert.equal(f.writes(), 1);
  }
});

test('consent preset preserves unknown nested choices and rejects incompatible existing objects', async () => {
  const { presets, helper } = load();
  const p = presets['consent-o-matic'];
  const f = fixture(p.id, {consentValues: {A:true, future:true}});
  await helper(f.browser,p,true);
  assert.equal(f.state.consentValues.future,true);
  assert.equal(f.state.consentValues.A,false);
  const bad = fixture(p.id, {consentValues: 'invalid'});
  await assert.rejects(() => helper(bad.browser,p,true), /Unexpected object/);
  assert.equal(bad.writes(),0);
});

test('wrong extension context refuses before accessing storage', async () => {
  const { presets, helper } = load();
  await assert.rejects(() => helper({ runtime:{id:'other'} }, presets.sponsorblock, true), /Wrong extension/);
});

test('generated Nix snippets stay scoped to the intended extension', { skip: !process.env.FIREFOX_SETTINGS_SNIPPETS }, async () => {
  const { presets } = load();
  for (const [name, preset] of Object.entries(presets)) {
    const path = `${process.env.FIREFOX_SETTINGS_SNIPPETS}/${name}`;
    const f = fixture(preset.id, { unrelated: 'private-test-placeholder' });
    const preview = readFileSync(`${path}.preview.js`, 'utf8');
    const apply = readFileSync(`${path}.apply.js`, 'utf8');
    assert.equal((await vm.runInNewContext(preview, { browser: f.browser })).status, 'preview');
    assert.equal(f.writes(), 0);
    assert.equal((await vm.runInNewContext(apply, { browser: f.browser })).status, 'applied');
    for (const [k,v] of Object.entries(preset.settings)) assert.deepEqual(f.state[k], v);
    assert.equal(f.state.unrelated, 'private-test-placeholder');
    await assert.rejects(() => vm.runInNewContext(apply, { browser: { runtime: { id: 'other' } } }), /Wrong extension/);
  }
});
