// Synthetic records and credentials for the disposable Compose fixture.
const analytics = db.getSiblingDB("analytics");
for (const name of ["bench_customers", "bench_order_lines", "bench_orders", "bench_products"]) {
  analytics.createCollection(name);
}
analytics.createRole({
  role: "ordersReader",
  privileges: ["bench_customers", "bench_order_lines", "bench_orders", "bench_products", "orders", "shipping_zones"].map(collection => ({ resource: { db: "analytics", collection }, actions: ["find"] })),
  roles: [],
});
const reference = db.getSiblingDB("reference");
reference.createRole({role:"regionReader", privileges:[{resource:{db:"reference",collection:"regions"},actions:["find"]}], roles:[]});
reference.regions.insertMany([{_id:"Madrid",region:"Iberia"}, {_id:"Porto",region:"Iberia"}]);
analytics.createUser({
  user: "reporter",
  pwd: "local-demo-only",
  roles: [{ role: "ordersReader", db: "analytics" }, {role:"regionReader",db:"reference"}],
});
analytics.orders.insertMany([
  { _id: "order-001", amount: 42, customer: { city: "Madrid" }, paid: true },
  { _id: "order-002", amount: 17, customer: { city: "Porto" }, paid: false },
]);
analytics.shipping_zones.insertMany([
  { _id: "order-001", region: "EU-South" },
  { _id: "order-002", region: "EU-West" },
]);
analytics.orders.createIndex({ amount: 1 });
