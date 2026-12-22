// @timeout 20000
return {
  info: await probe.api.ProbeInfo(),
  build: await probe.api.GetBuildInfo(),
  userAgent: navigator.userAgent,
};
