import http from 'k6/http';
import { ANA, API, measure, summary, options } from './lib.js';

export { options };

export default function () {
  const body = JSON.stringify({ calendario: { expiracao: 3600 }, valor: { original: '1.00' }, chave: 'ana.souza@example.com' });
  measure(() => http.post(`${API}/api/v2/cob`, body, { headers: { 'Content-Type': 'application/json', 'X-Account-Id': ANA } }),
    (r) => r.status === 201);
}

export const handleSummary = summary('cob');
