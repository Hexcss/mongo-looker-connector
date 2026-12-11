import assert from 'node:assert/strict';

export async function verifyReference(page) {
  await page.getByRole('link', {name:'Pipeline workspace',exact:true}).click();
  const select = (label, value) => page.getByRole('combobox', {name:label,exact:true}).selectOption(value);
  await select('Connection','sales-lab');
  await select('Database','mlc-sandbox');
  await select('Collection','bench_orders');
  const input = page.getByRole('textbox',{name:'Aggregation pipeline',exact:true});
  await input.fill(JSON.stringify([
    {$match:{fixtureVersion:'sales-v1',channel:'web'}},
    {$group:{_id:'$region',orders:{$sum:1}}}
  ]));
  await select('Operation','$lookup');
  await select('Join database','mlc-reference');
  await select('Join collection','regions');
  await page.getByLabel('Local field').fill('_id');
  await page.getByLabel('Foreign field').fill('_id');
  await page.getByLabel('Output field').fill('ref');
  await page.getByLabel('One row per match').check();
  await page.getByRole('button',{name:'Add stage'}).click();
  const pipeline=JSON.parse(await input.inputValue());
  assert.deepEqual(pipeline[2].$lookup.from,{db:'mlc-reference',coll:'regions'});
  pipeline.push({$project:{_id:0,orders:1,territory:'$ref.territory'}},{$sort:{territory:1}});
  await input.fill(JSON.stringify(pipeline));
  const resultPromise=page.waitForResponse(response => {
    const req=response.request();
    if (req.method()!=='POST' || !response.url().endsWith('/workspace/preview')) return false;
    const body=req.postDataJSON();
    return body.connectionId==='sales-lab' && JSON.stringify(body.pipeline)===JSON.stringify(pipeline);
  });
  await page.getByRole('button',{name:'Run preview'}).click();
  const result=await resultPromise;
  assert.equal(result.status(),200);
  const {rows}=await result.json();
  assert.equal(rows.length,4);
  assert.equal(rows.reduce((sum,row)=>sum+row[0],0),3333);
  const table=page.getByRole('region',{name:'Preview results'});
  for (const territory of ['Northern','Western','Southern','Central']) {
    await table.getByRole('cell',{name:territory+' territory',exact:true}).waitFor();
  }
  console.log('The pipeline editor joined web orders to four territories across two live databases.');
}
