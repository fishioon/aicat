const fs = require("node:fs");
const path = require("node:path");

function seedRoomProvider(home, models = ["room-a", "room-b"]) {
  const baseUrl = "http://127.0.0.1:1/v1";
  for (const dir of ["state", "credentials"]) fs.mkdirSync(path.join(home, dir), { recursive: true, mode: 0o700 });
  fs.writeFileSync(path.join(home, "credentials/providers.json"), JSON.stringify({ fixture: { baseUrl, key: "fixture-key" } }), { mode: 0o600 });
  fs.writeFileSync(path.join(home, "state/provider-models.json"), JSON.stringify({
    fixture: { models: models.map(id => ({ id })), syncedAt: new Date().toISOString() },
  }));
  return [{ id: "fixture", name: "Room fixture", baseUrl, credential: "fixture" }];
}

module.exports = { seedRoomProvider };
