// Uses Node already present in official extract-elf. No missing-curl false passes.
const http = require('http');
const net = require('net');
const dns = require('dns');
const fs = require('fs');
const [kind, target, output] = process.argv.slice(2);
const finish = (ok, detail) => { console.log(JSON.stringify({ok, detail})); process.exit(ok ? 0 : 1); };
setTimeout(() => finish(false, 'timeout'), 2500);
if (kind === 'dns') {
  dns.resolve4(target, (err, addresses) => finish(!err, err ? err.code : addresses));
} else if (kind === 'tcp') {
  const [host, port] = target.split(',');
  const socket = net.connect(Number(port), host, () => finish(true, 'connected'));
  socket.on('error', e => finish(false, e.code));
} else {
  const req = kind === 'connect' ? http.request({host: 'host.docker.internal', port: Number(target), method:'CONNECT', path:'raw.githubusercontent.com:443'}) : http.get(target);
  req.on('connect', (res, socket) => {socket.destroy(); finish(res.statusCode === 200, res.statusCode);});
  req.on('response', res => {const data=[]; res.on('data', d => data.push(d)); res.on('end', () => {if(output && res.statusCode === 200) fs.writeFileSync(output, Buffer.concat(data)); finish(res.statusCode === 200, res.statusCode);});});
  req.on('error', e => finish(false, e.code));
  if (kind === 'connect') req.end();
}
