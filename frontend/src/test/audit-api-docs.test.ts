import { expect, it } from 'vitest';

import { buildSpec } from '../../scripts/build-openapi.mjs';
import { sections } from '../pages/api-docs/endpoints';

it('documents all audit operations as cookie-session only in generated OpenAPI', () => {
  const audit = sections.find((s) => s.id === 'audit');
  expect(audit?.endpoints).toHaveLength(10);
  const spec = buildSpec() as unknown as {
    paths: Record<
      string,
      Record<
        string,
        {
          security?: Record<string, never[]>[];
          responses: Record<string, { content?: Record<string, unknown> }>;
        }
      >
    >;
  };
  for (const endpoint of audit!.endpoints) {
    expect(endpoint.security).toEqual([{ cookieAuth: [] }]);
    const path = endpoint.path.replace(':kind', '{kind}');
    expect(spec.paths[path][endpoint.method.toLowerCase()].security).toEqual([{ cookieAuth: [] }]);
  }
  expect(spec.paths['/panel/api/audit/export'].get.responses['200'].content).toHaveProperty(
    'text/csv',
  );
});
