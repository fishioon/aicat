const fs = require("node:fs");
const path = require("node:path");

function seedRoomProvider(home, models = ["room-a", "room-b"]) {
  fs.writeFileSync(path.join(home, "providers.json"), JSON.stringify({ providers: [
    { id: "fixture", name: "Room fixture", baseUrl: "http://127.0.0.1:1/v1", key: "fixture-key" },
  ] }), { mode: 0o600 });
  fs.writeFileSync(path.join(home, "provider-models.json"), JSON.stringify({
    fixture: { models: models.map(id => ({ id })), syncedAt: new Date().toISOString() },
  }));
}

module.exports = { seedRoomProvider };
