import { CARLOS_KEY, call, measure, resolve, succeeded, summary, options } from './lib.js';

export { options };

export default function () {
  const resolution = resolve(CARLOS_KEY); // a resolution pays once; only the payment is measured
  measure(() => call('PaymentService/CreatePayment', { resolution_id: resolution, amount_cents: 1, acknowledge_risk: true }), succeeded);
}

export const handleSummary = summary('pay-spi');
