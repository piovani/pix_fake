// What the load scripts share: the gRPC connection, the accounts of the wallet's seed and the summary.
import grpc from 'k6/net/grpc';
import { check, fail } from 'k6';
import { Trend, Rate } from 'k6/metrics';

export const ANA = '0a1b2c3d-0001-4000-8000-000000000001'; // pays
export const BRUNO_KEY = '+5511999990002'; // same wallet: a book transfer
export const CARLOS_KEY = '+5521999990003'; // at Banco Alfa: through the SPI
export const API = __ENV.WALLET_API || 'http://localhost:9091';

const latency = new Trend('op_duration', true);
const errors = new Rate('op_errors');

export const options = {
  vus: Number(__ENV.LOAD_VUS || 10),
  duration: __ENV.LOAD_DURATION || '60s',
  summaryTrendStats: ['med', 'p(95)', 'p(99)', 'max'],
  // a script whose calls mostly fail measures the failure, not the path
  thresholds: { op_errors: ['rate<0.01'] },
};

const client = new grpc.Client();
client.load(['../wallet/api/proto'], 'wallet/v1/payment.proto', 'wallet/v1/account.proto');
let connected = false;

export function call(method, request) {
  if (!connected) {
    client.connect(__ENV.WALLET_GRPC || 'localhost:9090', { plaintext: true });
    connected = true;
  }
  return client.invoke(`wallet.v1.${method}`, request);
}

// measure records the latency and the outcome of the operation the script is about.
export function measure(operation, ok) {
  const start = Date.now();
  const res = operation();
  latency.add(Date.now() - start);
  const good = check(res, { ok: ok });
  errors.add(!good);
  if (!good && __ITER === 0) console.error(JSON.stringify(res.error || res.body));
  return res;
}

export const succeeded = (r) => r && r.status === grpc.StatusOK;

export function resolve(key) {
  const res = call('PaymentService/ResolveKey', { account_id: ANA, key: key });
  if (!succeeded(res)) fail(`resolve ${key}: ${JSON.stringify(res.error)}`);
  return res.message.resolutionId;
}

export function summary(name) {
  return (data) => {
    const d = data.metrics.op_duration.values;
    const round = (n) => Math.round(n * 10) / 10;
    const result = {
      name: name,
      requests: data.metrics.iterations.values.count,
      perSecond: round(data.metrics.iterations.values.rate),
      p50Ms: round(d.med),
      p95Ms: round(d['p(95)']),
      p99Ms: round(d['p(99)']),
      errorRate: data.metrics.op_errors.values.rate,
    };
    const line = `${name}: ${result.requests} requests, ${result.perSecond}/s, p50 ${result.p50Ms} ms, p95 ${result.p95Ms} ms, ` +
      `p99 ${result.p99Ms} ms, errors ${(result.errorRate * 100).toFixed(2)}%\n`;
    return { stdout: line, [`${__ENV.LOAD_OUT || 'out'}/${name}.json`]: JSON.stringify(result) + '\n' };
  };
}
