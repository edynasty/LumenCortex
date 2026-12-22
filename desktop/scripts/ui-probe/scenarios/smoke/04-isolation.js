// The app read only the isolated configuration: the one model is the probe's.
const config = await probe.api.GetConfigState();
const models = (config.models ?? []).map((m) => ({ ref: m.ref, providerName: m.providerName, apiKeySet: m.apiKeySet }));
return {
  models,
  globalPath: config.globalPath,
  pass: models.length === 1 && models[0].ref === "probe/model",
};
