// Match the Firestore Enterprise fixture in deploy/sandbox/seed.py.
sales.orders.insertMany([
  { _id: "order-001", amount: 42, orderedAt: ISODate("2026-11-01T12:00:00Z") },
  { _id: "order-002", amount: 17, orderedAt: ISODate("2026-11-02T15:30:00Z") },
]);
sales.shipping_zones.insertMany([
  { _id: "order-001", region: "EU-South" },
  { _id: "order-002", region: "EU-West" },
]);
sales.orders.createIndex({ amount: 1 });
