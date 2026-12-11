import { readFile } from 'node:fs/promises';
import { chromium } from 'playwright';
import { verifyBenchmark } from './hosted-benchmark.js';

const origin = new URL(process.env.BENCHMARK_CONSOLE_URL || 'http://localhost:8091');
if (origin.protocol !== 'http:' || !['localhost', '127.0.0.1'].includes(origin.hostname) ||
    origin.username || origin.password || origin.pathname !== '/' || origin.search || origin.hash) {
  throw new Error('Choose a loopback self-hosted console URL.');
}
const email = process.env.BENCHMARK_EMAIL;
const path = process.env.BENCHMARK_PASSWORD_FILE;
if (!email || !path) throw new Error('Set BENCHMARK_EMAIL and BENCHMARK_PASSWORD_FILE for a local editor or owner.');
const browser = await chromium.launch();
try {
  const page = await browser.newPage({ locale: 'en-US' });
  await page.goto(origin.href);
  await page.getByLabel('Email address').fill(email);
  await page.getByLabel('Password', { exact: true }).fill((await readFile(path, 'utf8')).trim());
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await page.getByRole('link', { name: 'Sales dashboard', exact: true }).waitFor();
  await verifyBenchmark(page);
} finally {
  await browser.close();
}
