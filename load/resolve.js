import { BRUNO_KEY, CARLOS_KEY, ANA, call, measure, succeeded, summary, options } from './lib.js';

export { options };

export default function () {
  const key = __ITER % 2 ? BRUNO_KEY : CARLOS_KEY;
  measure(() => call('PaymentService/ResolveKey', { account_id: ANA, key: key }), succeeded);
}

export const handleSummary = summary('resolve');
