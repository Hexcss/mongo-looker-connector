'use strict';

const $ = id => document.getElementById(id);
const menu = document.querySelector('.menu');
menu.addEventListener('click', () => menu.setAttribute('aria-expanded', $('nav').classList.toggle('open')));
document.addEventListener('keydown', event => {
  if (event.key === 'Escape' && $('nav').classList.contains('open')) {
    menu.click();
    menu.focus();
  }
});

// All sample chart data stays in the browser. The four series add up to the displayed total.
function updateReport() {
  const region = $('region').value;
  const samples = {
    North: [2522, 402730, [9, 8, 10, 11, 12, 12, 10, 11, 14, 15, 13, 15, 18, 19, 17, 16, 15, 18, 16, 13, 15, 19, 18, 19, 17, 17, 19, 21, 20, 23]],
    Central: [2449, 381105, [8, 10, 11, 9, 11, 13, 12, 11, 12, 17, 18, 15, 13, 16, 14, 14, 17, 19, 16, 16, 15, 17, 18, 16, 19, 21, 22, 19, 21, 23]],
    South: [2493, 367480, [6, 9, 8, 11, 10, 12, 10, 9, 10, 12, 10, 12, 15, 13, 17, 18, 14, 16, 19, 18, 16, 18, 20, 21, 18, 16, 18, 18, 20, 22]],
    West: [2536, 372700, [8, 7, 9, 10, 9, 11, 12, 10, 13, 12, 14, 15, 13, 15, 14, 13, 12, 15, 19, 20, 18, 20, 21, 18, 18, 19, 22, 21, 24, 23]]
  };
  const series = region === 'All' ? Object.values(samples) : [samples[region]];
  let count = 0, total = 0;
  const values = Array(30).fill(0);
  for (const [orders, amount, weights] of series) {
    count += orders;
    total += amount;
    const sum = weights.reduce((n, k) => n + k);
    weights.forEach((v, i) => { values[i] += amount * v / sum; });
  }
  $('revenue').textContent = '€' + total.toLocaleString('en-US');
  $('orders').textContent = count.toLocaleString('en-US') + ' orders';
  $('match').textContent = region === 'All' ? '' : '{$match:{region:"' + region + '"}},\n  ';
  const min = Math.min(...values), span = Math.max(...values) - min;
  const y = v => (110 - 98 * (v - min) / span).toFixed(1);
  const line = 'M' + values.map((v, i) => (4 + 420 * i / 29).toFixed(1) + ' ' + y(v)).join(' L');
  $('line').setAttribute('d', line);
  $('area').setAttribute('d', line + ' L424 125 H4 Z');
  $('point').setAttribute('cy', y(values.at(-1)));
}
if ($('region')) {
  $('region').addEventListener('change', updateReport);
  updateReport();
}

if ($('connector')) {
  $('connector-url').value = $('connector').href;
  $('copy-connector').hidden = false;
}

for (const button of document.querySelectorAll('[data-copy]')) {
  button.onclick = async () => {
    const field = $(button.dataset.copy);
    try {
      await navigator.clipboard.writeText(field.value);
      $('result').textContent = 'Copied ' + field.labels[0].textContent.toLowerCase() + '.';
    } catch {
      field.hidden = false;
      field.focus();
      field.select();
      $('result').textContent = 'Copy the selected text with your keyboard.';
    }
  };
}

if ($('request')) {
  const form = $('request');
  const preview = document.body.dataset.stage === 'preview';
  let action;
  function reset(next) {
    // Keep an origin typed while the deferred script was downloading.
    if (action !== undefined) form.reset();
    action = next;
    $('origin').readOnly = false;
    $('start').setAttribute('aria-pressed', next === 'prepare');
    $('resume').setAttribute('aria-pressed', next === 'status');
    $('lookup').hidden = next !== 'status';
    $('reference').required = next === 'status';
    $('instructions').hidden = $('edit').hidden = true;
    $('confirm').required = false;
    $('error').textContent = $('result').textContent = '';
    $('submit').hidden = false;
    $('submit').textContent = next === 'status' ? 'Check status' : 'Generate DNS record';
  }
  reset('prepare');
  for (const id of ['start', 'edit', 'resume']) {
    $(id).onclick = () => {reset(id === 'resume' ? 'status' : 'prepare'); $('origin').focus();};
  }
  form.onsubmit = async event => {
    event.preventDefault();
    $('error').textContent = $('result').textContent = '';
    const origin = $('origin').value.trim();
    if (!/^https:\/\/(?:[A-Za-z0-9-]+\.)+[A-Za-z]{2,63}\/?$/.test(origin)) {
      $('error').textContent = 'Enter an HTTPS hostname only. Remove any path, port, credentials or query.';
      return;
    }
    const id = action === 'status' ? $('reference').value : $('ref').value;
    const buttons = [...document.querySelectorAll('.panel button')];
    buttons.forEach(b => b.disabled = true);
    $('origin').readOnly = $('reference').readOnly = true;
    try {
      const request = action => fetch('/api/registration', {method:'POST', headers:{'Content-Type':'application/json'},
        body: JSON.stringify({origin, id, action}), signal:AbortSignal.timeout(12000)});
      let response = await request(action);
      if (action === 'status' && response.status === 404) {
        response = await request('prepare');
        if (response.ok) action = 'prepare';
      }
      const data = await response.json();
      if (!response.ok) {
        $('error').textContent = data.error || 'Please try again.';
        return;
      }
      if (action === 'prepare') {
        action = 'verify';
        $('lookup').hidden = true;
        $('reference').required = false;
        $('instructions').hidden = $('edit').hidden = false;
        $('origin').value = data.origin;
        $('dns-name').value = data.name;
        $('dns-value').value = data.txt;
        $('ref').value = data.id;
        $('confirm').required = !preview;
        $('consent').hidden = $('submit').hidden = preview;
        $('submit').textContent = 'Verify and request registration';
        if (preview) $('proof-hint').textContent = 'Example only. Do not publish this record. Generate a fresh one when registration opens.';
        $('dns-name').focus();
      } else {
        const messages = {
          pending: 'DNS verified. Your request is waiting for publisher review.',
          approved: 'Approved for packaging. Confirm deployment with the publisher before connecting.',
          revoked: 'This registration was withdrawn. Contact support if you still need access.'
        };
        $('result').textContent = messages[data.state];
        if (action === 'verify') {
          $('consent').hidden = $('submit').hidden = true;
          $('confirm').required = false;
        }
      }
    } catch {
      $('error').textContent = 'Could not reach the registration service. Please retry.';
    } finally {
      buttons.forEach(b => b.disabled = false);
      $('origin').readOnly = action === 'verify';
      $('reference').readOnly = false;
    }
  };
  $('submit').disabled = false;
}
