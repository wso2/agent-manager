
const http = require("node:http");

const PORT = 9000;

const organization = {
  name: "demo-org",
  handle: "demo-org",
  displayName: "Demo Organization",
  description: "Local development organization",
  namespace: "demo-org",
  status: "Active",
  createdAt: "2026-01-01T00:00:00Z"
};

const server = http.createServer((req, res) => {
  const pathname = new URL(
    req.url,
    "http://localhost:9000"
  ).pathname;

  res.setHeader(
    "Access-Control-Allow-Origin",
    "http://localhost:3000"
  );
  res.setHeader(
    "Access-Control-Allow-Methods",
    "GET, OPTIONS"
  );
  res.setHeader(
    "Access-Control-Allow-Headers",
    "Content-Type, Authorization"
  );
  res.setHeader("Content-Type", "application/json");

  console.log(`${req.method} ${pathname}`);

  if (req.method === "OPTIONS") {
    res.writeHead(204);
    return res.end();
  }

  function send(status, data) {
    res.writeHead(status);
    res.end(JSON.stringify(data));
  }

  if (req.method !== "GET") {
    return send(405, { message: "Method not allowed" });
  }

  if (pathname === "/api/v1/config") {
    return send(200, {});
  }

  if (pathname === "/api/v1/orgs") {
    return send(200, {
      organizations: [organization],
      pagination: {
        count: 1,
        offset: 0,
        limit: 10
      }
    });
  }

  if (pathname === "/api/v1/orgs/demo-org") {
    return send(200, organization);
  }

  return send(404, {
    message: "Mock endpoint not implemented"
  });
});

server.listen(PORT, "127.0.0.1", () => {
  console.log(`Mock API running on http://127.0.0.1:${PORT}`);
});
