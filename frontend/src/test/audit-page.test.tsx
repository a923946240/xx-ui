import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import AuditPage from '@/pages/audit/AuditPage';
import { HttpUtil, Msg } from '@/utils';
import { renderWithProviders } from './test-utils';
vi.mock('@/layouts/AppSidebar', () => ({ default: () => null }));
const config = { enabled: false, eventDays: 7, maxEvents: 200000, usageDays: 30 };
beforeEach(() => {
  vi.spyOn(HttpUtil, 'get').mockImplementation(
    async (url) =>
      new Msg(
        true,
        '',
        url.endsWith('/status')
          ? { config, geo: {}, events: 1, logEnabled: true, coverage: 'local-xray' }
          : url.endsWith('/events')
            ? {
                items: [
                  {
                    id: 1,
                    time: Date.now(),
                    email: 'alice',
                    sourceIp: '192.0.2.1',
                    targetHost: 'example.com',
                    targetPort: '443',
                    network: 'tcp',
                    outcome: 'accepted',
                    inbound: 'ss',
                    outbound: 'sg',
                  },
                ],
                total: 1,
                uniqueIps: 1,
              }
            : url.endsWith('/online')
              ? { users: [], supported: false }
              : [],
      ),
  );
  vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true, '', null));
});
describe('connection audit', () => {
  it('requires confirmation before configuring an access log', async () => {
    const implementation = vi.mocked(HttpUtil.get).getMockImplementation()!;
    vi.mocked(HttpUtil.get).mockImplementation(async (...args) =>
      args[0].endsWith('/status')
        ? new Msg(true, '', { config, geo: {}, logEnabled: false, templateRevision: 'fresh' })
        : implementation(...args),
    );
    renderWithProviders(
      <MemoryRouter>
        <AuditPage />
      </MemoryRouter>,
    );
    fireEvent.click(await screen.findByRole('button', { name: 'Configure access log' }));
    expect(HttpUtil.post).not.toHaveBeenCalled();
    const dialog = await screen.findByRole('dialog');
    fireEvent.click(within(dialog).getByRole('button', { name: 'Configure access log' }));
    await waitFor(() =>
      expect(HttpUtil.post).toHaveBeenCalledWith(
        '/panel/api/audit/log',
        { confirm: true, templateRevision: 'fresh' },
        expect.anything(),
      ),
    );
  });
  it('shows observed metadata and does not invent per-connection usage', async () => {
    renderWithProviders(
      <MemoryRouter>
        <AuditPage />
      </MemoryRouter>,
    );
    await screen.findByText('example.com:443');
    fireEvent.click(screen.getByRole('button', { name: 'Details' }));
    expect(await screen.findAllByText('Not provided by the core')).toHaveLength(2);
  });
  it('filters on explicit search and preserves the range', async () => {
    renderWithProviders(
      <MemoryRouter>
        <AuditPage />
      </MemoryRouter>,
    );
    await screen.findByText('example.com:443');
    fireEvent.change(screen.getByPlaceholderText('Target domain / IP'), {
      target: { value: 'video.example' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Search' }));
    await waitFor(() =>
      expect(HttpUtil.get).toHaveBeenCalledWith(
        '/panel/api/audit/events',
        expect.objectContaining({ target: 'video.example', page: 1, since: expect.any(Number) }),
        expect.anything(),
      ),
    );
  });
  it('keeps access records and settings readable if usage fails', async () => {
    const implementation = vi.mocked(HttpUtil.get).getMockImplementation()!;
    vi.mocked(HttpUtil.get).mockImplementation(async (...args) =>
      args[0].endsWith('/usage') ? new Msg(false, 'usage unavailable') : implementation(...args),
    );
    renderWithProviders(
      <MemoryRouter>
        <AuditPage />
      </MemoryRouter>,
    );
    await screen.findByText('example.com:443');
    expect(await screen.findByText('Audit collection is disabled')).toBeTruthy();
  });
});
