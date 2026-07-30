import http from 'k6/http';
import { check } from 'k6';

export const options = {
  stages: [
    { duration: '5s', target: 50 },
    { duration: '10s', target: 200 },
    { duration: '5s', target: 0 },
  ],
  thresholds: {
    http_req_failed: ['rate<0.01'],
    http_req_duration: ['p(95)<50'],
  },
};

export default function () {
  const params = {
    headers: {
      'X-API-Key': 'dev-key-12345',
    },
  };
  const res = http.get('http://localhost:8080/api', params);
  check(res, {
    'status is 200': (r) => r.status === 200,
    'has request id': (r) => r.headers['X-Request-Id'] !== undefined,
  });
}
