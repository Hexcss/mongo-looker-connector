import assert from 'node:assert/strict';

// Calculate the expected charts from the deterministic order sequence, separately
// from MongoDB's aggregation, transport and the browser chart implementation.
function expected(channel, startDay, selectedRegion) {
  const days = new Map(), regions = new Map(), customers = new Map(), categories = new Map(), lines = [];
  let count = 0, cents = 0;
  for (let i = 1; i <= 10000; i++) {
    const day = 1 + (Math.floor(i / 19) + i % 17) % 30;
    if (day < startDay || channel !== 'all' && ['web', 'retail', 'partner'][i % 3] !== channel) continue;
    const customer = 1 + (i * 71 + Math.floor(i / 43)) % 500;
    const region = ['North', 'Central', 'South', 'West'][(customer + Math.floor(i / 13)) % 4];
    if (selectedRegion !== 'all' && selectedRegion !== region) continue;
    const amount = 500 + (i * 127 + customer * 37) % 29500;
    for (const [map, key] of [[days, day], [regions, region], [customers, 'Account ' + String(customer).padStart(3, '0')]]) {
      const current = map.get(key) || { orders: 0, cents: 0 };
      map.set(key, { orders: current.orders + 1, cents: current.cents + amount });
    }
    count++; cents += amount;
    for (let position = 0; position < 2; position++) {
      const sku = 1 + (i * 11 + Math.floor(i / 13) + position * 23) % 64;
      const category = ['Accessories','Apparel','Electronics','Garden','Home','Office','Sports','Travel'][(sku - 1) % 8];
      const split = Math.floor(amount * (40 + i % 21) / 100);
      const lineCents = position === 0 ? split : amount - split;
      const bucket = categories.get(category) ?? { orders: 0, cents: 0 };
      categories.set(category, { orders: bucket.orders + 1, cents: bucket.cents + lineCents });
      lines.push({ day, line: (i - 1) * 2 + 1 + position, order: 'bench-order-' + String(i).padStart(5, '0'),
        sku: 'SKU-' + String(sku).padStart(3, '0'), region, cents: lineCents });
    }
  }
  const rank = map => [...map].sort(([a, x], [b, y]) => y.cents - x.cents || a.localeCompare(b));
  return { count, cents, days: [...days].sort(([a], [b]) => a - b), regions: rank(regions), customers: rank(customers).slice(0, 5),
    categories: rank(categories), lines: lines.sort((a, b) => b.day - a.day || b.line - a.line).slice(0, 5) };
}

export async function verifyBenchmark(page, samples = Number(process.env.MLC_BENCHMARK_SAMPLES ?? 10)) {
  assert.ok(Number.isInteger(samples) && samples >= 2 && samples <= 100, 'Choose 2–100 timed filter changes.');
  const money = new Intl.NumberFormat('en', { style: 'currency', currency: 'EUR' });
  const dayFormat = new Intl.DateTimeFormat('en', { month: 'short', day: 'numeric', timeZone: 'UTC' });
  async function check(channel, startDay, change, selectedRegion = 'all') {
    const rows = expected(channel, startDay, selectedRegion);
    const start = await page.evaluate(() => performance.now());
    await change();
    await page.waitForFunction(({ count, cents }) => {
      const result = document.querySelector('[data-testid="sales-results"]');
      return result && Number(result.dataset.orders) === count && Number(result.dataset.cents) === cents;
    }, { count: rows.count, cents: rows.cents }, { timeout: 60000 });
    const elapsed = await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve(performance.now())))));
    const result = page.getByTestId('sales-results');
    const queryMs = Number(await result.getAttribute('data-query-ms'));
    assert.ok(Number.isFinite(queryMs) && queryMs >= 0);
    const cellValues = group => result.getByRole('region', { name: group, exact: true })
      .locator('tbody tr').evaluateAll(elements => elements.map(tr => [...tr.children].map(cell => cell.textContent.trim())));
    const formatted = values => values.map(([label, row]) => [String(label), row.orders.toLocaleString('en'), money.format(row.cents / 100)]);
    assert.deepEqual(await cellValues('Sales by shipping region'), formatted(rows.regions));
    assert.deepEqual(await cellValues('Top customers'), formatted(rows.customers));
    assert.deepEqual(await cellValues('Daily sales'), formatted(rows.days.map(([day, row]) => [dayFormat.format(Date.UTC(2026, 10, day)), row])));
    assert.deepEqual(await cellValues('Sales by product category'), formatted(rows.categories));
    assert.deepEqual(await cellValues('Latest line items'), rows.lines.map(line => [line.order, line.sku, line.region, money.format(line.cents / 100)]));
    assert.equal(await result.getByRole('img', { name: 'Daily sales' }).locator('rect').count(), 31 - startDay);
    return { queryMs, renderMs: Math.round(elapsed - start) };
  }
  const initial = await check('all', 1, () => page.getByRole('link', { name: 'Sales dashboard', exact: true }).click());
  const channelControl = page.getByLabel('Channel', { exact: true });
  await check('all', 24, () => page.getByLabel('Period', { exact: true }).selectOption('24'));
  const region = page.getByLabel('Shipping region', { exact: true });
  await check('all', 24, () => region.selectOption('South'), 'South');
  await check('all', 24, () => region.selectOption('all'));
  const measurements = [];
  for (let i = 0; i < samples; i++) {
    const channel = i % 2 === 0 ? 'web' : 'retail';
    measurements.push(await check(channel, 24, () => channelControl.selectOption(channel)));
  }
  function percentile(key, p) {
    return measurements.map(item => item[key]).sort((a, b) => a - b)[Math.ceil(samples * p) - 1];
  }
  const evidence = { fixtureOrders: 10000, fixtureCustomers: 500, fixtureProducts: 64, fixtureOrderLines: 20000, initial, samples,
    filtered: { queryMs: { p50: percentile('queryMs', .5), p95: percentile('queryMs', .95) },
      renderMs: { p50: percentile('renderMs', .5), p95: percentile('renderMs', .95) } } };
  console.log('Verified sales dashboard ' + JSON.stringify(evidence));
  if (process.env.MLC_UI_SCREENSHOT_DIR) await page.screenshot({ path: process.env.MLC_UI_SCREENSHOT_DIR + '/sales-dashboard.png', fullPage: true });
  const language = page.locator('.language-picker select');
  await language.selectOption('es');
  await page.getByRole('heading', { name: 'Panel de ventas', exact: true }).waitFor();
  await page.getByRole('heading', { name: 'Ventas por categoría de producto', exact: true }).waitFor();
  assert.equal(await page.locator('html').getAttribute('lang'), 'es');
  await language.selectOption('en');
  await page.getByRole('heading', { name: 'Sales dashboard', exact: true }).waitFor();
  return evidence;
}
