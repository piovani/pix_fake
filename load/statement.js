import { ANA, call, measure, succeeded, summary, options } from './lib.js';

export { options };

export default function () {
  measure(() => call('AccountService/GetStatement', { account_id: ANA, page_size: 50 }), succeeded);
}

export const handleSummary = summary('statement');
