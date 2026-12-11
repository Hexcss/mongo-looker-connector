import { useEffect, useState } from 'react';
import { api, message } from './api';
import type { Connection, DatasetField, Result } from './api';
import { Alert, PageHeading } from './ui';
import './benchmark.css';

const copy = {
  en: {
    title: 'Sales dashboard', description: 'Explore synthetic orders from November 2026.',
    source: 'Data source', period: 'Period', month: 'November 1–30', week: 'November 24–30', channel: 'Channel',
    all: 'All channels', web: 'Online', retail: 'Retail', partner: 'Partner', allRegions: 'All regions',
    revenue: 'Sales value', orders: 'Orders', average: 'Average order', trend: 'Daily sales',
    region: 'Shipping region', regions: 'Sales by shipping region', customers: 'Top customers',
    customer: 'Customer', day: 'Day', values: 'View daily figures', query: 'Query time',
    categories: 'Sales by product category', category: 'Category', lines: 'Line items', recent: 'Latest line items', order: 'Order', product: 'Product',
    loading: 'Loading sales…', empty: 'No matching orders.', unavailable: 'Authorize the four sales benchmark collections in the same database and seed the fixture to open this dashboard.',
  },
  es: {
    title: 'Panel de ventas', description: 'Explora pedidos sintéticos de noviembre de 2026.',
    source: 'Origen de datos', period: 'Período', month: 'Del 1 al 30 de noviembre', week: 'Del 24 al 30 de noviembre', channel: 'Canal',
    all: 'Todos los canales', web: 'En línea', retail: 'Tienda', partner: 'Distribuidor', allRegions: 'Todas las regiones',
    revenue: 'Importe de ventas', orders: 'Pedidos', average: 'Pedido medio', trend: 'Ventas diarias',
    region: 'Región de envío', regions: 'Ventas por región de envío', customers: 'Principales clientes',
    customer: 'Cliente', day: 'Día', values: 'Ver cifras diarias', query: 'Tiempo de consulta',
    categories: 'Ventas por categoría de producto', category: 'Categoría', lines: 'Líneas', recent: 'Últimas líneas de pedido', order: 'Pedido', product: 'Producto',
    loading: 'Cargando ventas…', empty: 'No hay pedidos que coincidan.', unavailable: 'Autoriza las cuatro colecciones de ventas en la misma base de datos y carga los datos de prueba para abrir este panel.',
  }
};

type Channel = 'all' | 'web' | 'retail' | 'partner';
type Summary = { label: string; cents: number; orders: number };
type Detail = { line: string; order: string; sku: string; region: string; cents: number };
type Sales = { days: Summary[]; regions: Summary[]; customers: Summary[]; categories: Summary[]; recent: Detail[]; elapsed: number };
type Sample = { fields: DatasetField[]; rows: Result['rows'] };
type Locale = keyof typeof copy;

function records(result: Sample): Record<string, Result['rows'][number][number]>[] {
  return result.rows.map(row => Object.fromEntries(result.fields.map((field, i) => [field.name, row[i]])));
}

function summaries(result: Sample): Summary[] {
  return records(result).map(row => ({ label: String(row.label), cents: Number(row.cents), orders: Number(row.orders) }));
}

function SalesTable({ rows, heading, locale, money, countLabel }: { rows: Summary[]; heading: string; locale: Locale; money: Intl.NumberFormat; countLabel?: string }) {
  const t = copy[locale];
  return <table className="sales-table"><thead><tr><th scope="col">{heading}</th><th scope="col">{countLabel ?? t.orders}</th><th scope="col">{t.revenue}</th></tr></thead>
    <tbody>{rows.map(row => <tr key={row.label}><th scope="row">{row.label}</th><td>{row.orders.toLocaleString(locale)}</td><td>{money.format(row.cents / 100)}</td></tr>)}</tbody></table>;
}

export function Benchmark({ items, locale, refreshKey }: { items: Connection[]; locale: Locale; refreshKey: number }) {
  const t = copy[locale];
  const sources = items.flatMap(item => Object.entries(item.databases)
    .filter(([, names]) => ['bench_orders', 'bench_customers', 'bench_products', 'bench_order_lines'].every(name => names.includes(name)))
    .map(([database]) => ({ connectionId: item.id, database })));
  const [picked, setPicked] = useState('');
  const source = sources.find(item => JSON.stringify(item) === picked) ?? sources[0];
  const connectionId = source?.connectionId, database = source?.database;
  const [channel, setChannel] = useState<Channel>('all');
  const [region, setRegion] = useState('all');
  const [startDay, setStartDay] = useState(1);
  const [sales, setSales] = useState<Sales | null>(null);
  const [error, setError] = useState('');
  useEffect(() => {
    setSales(null); setError('');
    if (!connectionId || !database) return;
    const controller = new AbortController();
    const match = { $match: { fixtureVersion: 'sales-v1', day: { $gte: startDay },
      ...(channel === 'all' ? {} : { channel }), ...(region === 'all' ? {} : { region }) } };
    const group = (field: string) => ({ $group: { _id: '$' + field, cents: { $sum: '$amountCents' }, orders: { $sum: 1 } } });
    const project = (label = '$_id') => ({ $project: { _id: 0, label, cents: 1, orders: 1 } });
    const run = async (tail: object[], collection = 'bench_orders'): Promise<Sample> => {
      const body = JSON.stringify({ connectionId, database, collection, pipeline: [match, ...tail] });
      return (await api('workspace/preview', 'POST', body, controller.signal)).json();
    };
    const start = performance.now();
    Promise.all([
      run([group('day'), { $sort: { _id: 1 } }, project()]),
      run([group('region'), { $sort: { cents: -1, _id: 1 } }, project()]),
      run([group('customerId'), { $sort: { cents: -1, _id: 1 } }, { $limit: 5 },
        { $lookup: { from: 'bench_customers', localField: '_id', foreignField: '_id', as: 'customer' } },
        { $unwind: '$customer' }, project('$customer.name'), { $sort: { cents: -1, label: 1 } }]),
      run([{ $group: { _id: '$productId', cents: { $sum: '$lineCents' }, lines: { $sum: 1 } } },
        { $lookup: { from: 'bench_products', localField: '_id', foreignField: '_id', as: 'product' } }, { $unwind: '$product' },
        { $group: { _id: '$product.category', cents: { $sum: '$cents' }, orders: { $sum: '$lines' } } },
        { $sort: { cents: -1, _id: 1 } }, project()], 'bench_order_lines'),
      run([{ $sort: { day: -1, _id: -1 } }, { $limit: 5 },
        { $lookup: { from: 'bench_orders', localField: 'orderId', foreignField: '_id', as: 'sale' } }, { $unwind: '$sale' },
        { $lookup: { from: 'bench_products', localField: 'productId', foreignField: '_id', as: 'product' } }, { $unwind: '$product' },
        { $project: { _id: 0, line: '$_id', order: '$sale._id', region: '$sale.region', sku: '$product.sku', day: 1, cents: '$lineCents' } },
        { $sort: { day: -1, line: -1 } }], 'bench_order_lines')
    ]).then(([days, regions, customers, categories, lines]) => {
      if (!controller.signal.aborted) setSales({ days: summaries(days), regions: summaries(regions), customers: summaries(customers),
        categories: summaries(categories), recent: records(lines).map(row => ({ line: String(row.line), order: String(row.order),
          sku: String(row.sku), region: String(row.region), cents: Number(row.cents) })), elapsed: Math.round(performance.now() - start) });
    }).catch(reason => {
      if (!controller.signal.aborted) { setError(message(reason)); controller.abort(); }
    });
    return () => controller.abort();
  }, [connectionId, database, channel, region, startDay, refreshKey]);

  const money = new Intl.NumberFormat(locale, { style: 'currency', currency: 'EUR' });
  const axisMoney = new Intl.NumberFormat(locale, { style: 'currency', currency: 'EUR', notation: 'compact', maximumFractionDigits: 1 });
  const cents = sales?.days.reduce((sum, day) => sum + day.cents, 0) ?? 0;
  const count = sales?.days.reduce((sum, day) => sum + day.orders, 0) ?? 0;
  const dayFormat = new Intl.DateTimeFormat(locale, { month: 'short', day: 'numeric', timeZone: 'UTC' });
  const dayLabel = (day: number) => dayFormat.format(Date.UTC(2026, 10, day));
  const days = Array.from({ length: 31 - startDay }, (_, i) => {
    const day = i + startDay;
    return sales?.days.find(row => Number(row.label) === day) ?? { label: String(day), cents: 0, orders: 0 };
  });
  const peak = Math.max(1, ...days.map(day => day.cents));
  return <div className="sales-dashboard">
    <PageHeading title={t.title} description={t.description} />
    {!source ? <p>{t.unavailable}</p> : <>
      <div className="sales-controls">
        <label>{t.source}<select aria-label={t.source} value={JSON.stringify(source)} onChange={e => setPicked(e.target.value)}>
          {sources.map(item => <option key={JSON.stringify(item)} value={JSON.stringify(item)}>{item.connectionId} / {item.database}</option>)}</select></label>
        <label>{t.period}<select aria-label={t.period} value={startDay} onChange={e => setStartDay(Number(e.target.value))}><option value={1}>{t.month}</option><option value={24}>{t.week}</option></select></label>
        <label>{t.channel}<select aria-label={t.channel} value={channel} onChange={e => setChannel(e.target.value as Channel)}>{(['all','web','retail','partner'] as const).map(value => <option key={value} value={value}>{t[value]}</option>)}</select></label>
        <label>{t.region}<select aria-label={t.region} value={region} onChange={e => setRegion(e.target.value)}><option value="all">{t.allRegions}</option>
          {Object.entries({ North: 'Norte', Central: 'Central', South: 'Sur', West: 'Oeste' }).map(([value, name]) =>
            <option key={value} value={value}>{locale === 'es' ? name : value}</option>)}</select></label>
      </div>
      {error ? <Alert>{error}</Alert> : !sales ? <p className="loading" role="status">{t.loading}</p> : !count ? <p role="status">{t.empty}</p> :
      <section className="sales-results" data-testid="sales-results" data-orders={count} data-cents={cents} data-query-ms={sales.elapsed} aria-label={t.title}>
        <dl className="sales-metrics"><div><dt>{t.revenue}</dt><dd>{money.format(cents / 100)}</dd></div>
          <div><dt>{t.orders}</dt><dd>{count.toLocaleString(locale)}</dd></div>
          <div><dt>{t.average}</dt><dd>{money.format(cents / count / 100)}</dd></div></dl>
        <section className="panel sales-trend" aria-label={t.trend}><header className="panel-header"><h2>{t.trend}</h2><span>{t.query} · {sales.elapsed.toLocaleString(locale)} ms</span></header>
          <div className="sales-plot"><div className="sales-scale" aria-hidden="true">
            {[peak, peak / 2, 0].map((value, i) => <span key={i}>{axisMoney.format(value / 100)}</span>)}</div>
            <svg viewBox="0 0 760 145" preserveAspectRatio="none" role="img" aria-label={t.trend}>
            {[8, 72, 138].map(y => <line key={y} x1={0} x2={760} y1={y} y2={y} />)}
            {days.map((day, i) => { const slot = 760 / days.length, height = day.cents / peak * 130;
              return <rect key={day.label} x={i * slot + 2} y={138 - height} width={slot - 4} height={height}><title>{dayLabel(Number(day.label))} · {money.format(day.cents / 100)}</title></rect>; })}
          </svg><div className="sales-axis"><span>{dayLabel(startDay)}</span><span>{dayLabel(30)}</span></div></div>
          <details><summary>{t.values}</summary><SalesTable rows={days.map(day => ({ ...day, label: dayLabel(Number(day.label)) }))} heading={t.day} locale={locale} money={money} /></details>
        </section>
        <div className="sales-breakdowns">
          <section className="panel" aria-label={t.regions}><header className="panel-header"><h2>{t.regions}</h2></header>
            <SalesTable rows={sales.regions} heading={t.region} locale={locale} money={money} /></section>
          <section className="panel" aria-label={t.customers}><header className="panel-header"><h2>{t.customers}</h2></header>
            <SalesTable rows={sales.customers} heading={t.customer} locale={locale} money={money} /></section>
          <section className="panel" aria-label={t.categories}><header className="panel-header"><h2>{t.categories}</h2></header>
            <SalesTable rows={sales.categories} heading={t.category} locale={locale} money={money} countLabel={t.lines} /></section>
          <section className="panel" aria-label={t.recent}><header className="panel-header"><h2>{t.recent}</h2></header>
            <div className="sales-scroll"><table className="sales-table"><thead><tr>
              {[t.order,t.product,t.region,t.revenue].map(label => <th key={label} scope="col">{label}</th>)}</tr></thead>
              <tbody>{sales.recent.map(item => <tr key={item.line}><th scope="row">{item.order}</th><td>{item.sku}</td><td>{item.region}</td><td>{money.format(item.cents / 100)}</td></tr>)}</tbody>
            </table></div></section>
        </div>
      </section>}
    </>}
  </div>;
}
