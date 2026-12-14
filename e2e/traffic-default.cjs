const { runE2E } = require("./lib/harness.cjs");
const { scenarios } = require("./traffic.cjs");
const run = ({ verify = scenarios["traffic-default"], scenario = "traffic-default", fixture } = {}) =>
  runE2E({ scenario, fixture, upstream: true }, verify);
module.exports = Object.assign(scenarios["traffic-default"], { run });
