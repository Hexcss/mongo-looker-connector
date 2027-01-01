// Run against the local, non-collecting preview only.
import assert from 'node:assert/strict';
import {chromium, firefox} from 'playwright';
import {createRequire} from 'node:module';
import {spawn} from 'node:child_process';
import {once} from 'node:events';
import {setTimeout as wait} from 'node:timers/promises';

const require = createRequire(import.meta.url);
const port = '18094';
const base = 'http://127.0.0.1:' + port;
const server = spawn(process.argv[2], [], {env:{PORT:port,SITE_CONNECTOR_ID:'Example-deployment_001'}, stdio:'inherit'});
try {
  for (let attempt=0;attempt<80;attempt++) {
    if (server.exitCode !== null) throw Error('Could not start preview');
    try { if ((await fetch(base)).ok) break; } catch {}
    await wait(100);
  }
  for (const engine of process.env.FIREFOX ? [chromium, firefox] : [chromium]) {
    const browser = await engine.launch();
    try {
      const page = await browser.newPage();
      await page.addInitScript({path:require.resolve('axe-core/axe.min.js')});
      const errors = [];
      page.on('pageerror', e => errors.push(e.message));
      page.on('console', e => { if(e.type() === 'error') errors.push(e.text()); });
      // The form can be painted and filled before the deferred script arrives.
      const {promise:hold, resolve:release} = Promise.withResolvers();
      await page.route('**/assets/site.js', async route => {await hold; await route.continue();}, {times:1});
      await page.goto(base+'/register',{waitUntil:'commit'});
      await page.fill('#origin','https://reports.company.com');
      const disabled = await page.isDisabled('#submit');
      release();
      await page.waitForLoadState('load');
      assert.equal(disabled,true,'wait for registration handler before allowing submission');
      assert.equal(await page.inputValue('#origin'),'https://reports.company.com');
      assert.equal(await page.isEnabled('#submit'),true);
      // Copy the original connector link for another browser profile, even if the
      // user arrived at setup with an account selector or a stale callback query.
      await page.goto(base+'/setup?authuser=1&code=stale');
      const cleanLink = 'https://lookerstudio.google.com/datasources/create?connectorId=Example-deployment_001';
      assert.equal(await page.getByRole('link',{name:'Open in Looker Studio'}).getAttribute('href'),cleanLink);
      const copy = page.getByRole('button',{name:'Copy connector link'});
      assert.ok(await copy.isVisible(),'offer a private-window handoff before opening Google');
      await page.evaluate(() => Object.defineProperty(navigator,'clipboard',{value:{
        async writeText(link) { window.copiedLink = link; }
      }, configurable:true}));
      await copy.click();
      assert.equal(await page.evaluate(() => window.copiedLink),cleanLink);
      await page.evaluate(() => Object.defineProperty(navigator,'clipboard',{value:undefined}));
      await copy.click();
      const manualLink = page.getByRole('textbox',{name:'Connector link'});
      assert.equal(await manualLink.evaluate(field => field.value.slice(field.selectionStart,field.selectionEnd)),cleanLink);
      await page.click('a[href="/support#google-consent"]');
      assert.ok(await page.locator('#google-consent').isVisible(),'show recovery steps at the support link');
      for (const width of [1440,390,320,960]) {
        await page.setViewportSize({width,height:940});
        for (const slug of ['','register','setup','support','privacy','terms']) {
          const res = await page.goto(base+'/'+slug);
          assert.equal(res.status(),200);
          await page.evaluate(() => document.fonts.ready);
          assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth),false,slug+' overflows at '+width);
          if (process.env.SHOTS && ['', 'register'].includes(slug)) {
            await page.screenshot({path:process.env.SHOTS+'/'+(slug||'home')+width+'.png'});
          }
          if (width === 1440) {
            const issues=await page.evaluate(async () => (await axe.run(document,{runOnly:{type:'tag',values:['wcag2a','wcag2aa','wcag21aa']}})).violations.map(v=>[v.id,v.nodes.map(n=>n.target)]));
            assert.deepEqual(issues,[],slug+' accessibility '+JSON.stringify(issues));
          }
        }
        await page.goto(base);
        await page.selectOption('#region','North');
        assert.equal(await page.innerText('#revenue'),'€402,730');
        assert.match(await page.innerText('#match'),/North/);
        if(width<900)await page.click('.menu');
        await page.click('#nav a[href="/register"]');
        await page.fill('#origin','https://reports.company.com/admin');
        await page.click('#submit');
        assert.match(await page.innerText('#error'),/hostname/);
        await page.fill('#origin','https://reports.company.com');
        await page.click('#submit');
        await page.waitForSelector('#instructions:visible');
        assert.equal(await page.inputValue('#dns-name'),'_mlc.reports.company.com');
        assert.match(await page.inputValue('#dns-value'),/^mlc-reporting-v1=[0-9a-f]{64}$/);
        assert.equal(await page.isVisible('#submit'),false);
        await page.click('#edit');
        assert.equal(await page.inputValue('#origin'),'');
      }
      assert.deepEqual(errors,[]);
      console.log(engine.name(), 'connector link, consent help, registration, chart, six routes, accessibility and four viewport checks passed');
    } finally {await browser.close();}
  }
} finally {
  if(server.exitCode===null){server.kill();await once(server,'exit');}
}
