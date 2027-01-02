// Run only in the intended add-on's own Firefox developer toolbox.
(async (browser, preset, apply) => {
  if (browser.runtime.id !== preset.id) {
    throw new Error('Wrong extension: expected ' + preset.id);
  }
  const desired = preset.settings;
  const keys = Object.keys(desired);
  const current = await browser.storage.sync.get(keys);
  const changes = {};
  for (const key of keys) {
    const value = desired[key];
    const old = current[key];
    if (value !== null && typeof value === 'object' && !Array.isArray(value)) {
      if (old !== undefined && (old === null || typeof old !== 'object' || Array.isArray(old))) {
        throw new Error('Unexpected object for declared key: ' + key);
      }
      if (Object.entries(value).some(([k, v]) => old?.[k] !== v)) {
        changes[key] = { ...old, ...value };
      }
    } else if (old !== value) {
      changes[key] = value;
    }
  }
  const changed = Object.keys(changes);
  if (apply && changed.length) {
    await browser.storage.sync.set(changes);
    const actual = await browser.storage.sync.get(keys);
    for (const [key, value] of Object.entries(desired)) {
      const matches = value !== null && typeof value === 'object' && !Array.isArray(value)
        ? Object.entries(value).every(([k, v]) => actual[key]?.[k] === v)
        : actual[key] === value;
      if (!matches) throw new Error('Setting was not saved: ' + key);
    }
  }
  // Never return the current values or the merged object: unrelated keys in
  // the existing store may contain private extension state.
  return { status: apply ? 'applied' : 'preview', changed, desired };
})
