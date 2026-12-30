import {Page, Route, expect, test} from '@playwright/test';
import type {Lines, Metrics, Vulnerabilities} from '../src/types';
import {answer, show} from './page';

const END = 1798640040;

const metrics: Metrics = {
    team: 'team-a',
    app: 'shop',
    env: 'staging',
    start: END - 3600,
    end: END,
    step: 30,
    charts: [
        {
            id: 'requests',
            title: 'Requests by status',
            unit: 'per second',
            series: [
                {name: '2xx', points: [{time: END - 60, value: 9}, {time: END - 30, value: 4}, {time: END, value: 1.5}]},
                {name: '5xx', points: [{time: END - 60, value: 0.5}]}
            ]
        },
        {id: 'restarts', title: 'Restarts', unit: 'count', series: []}
    ]
};

const vulnerabilities: Vulnerabilities = {
    images: [{image: 'ghcr.io/bnidp/shop:v1.0.0', scanned: END, found: {CRITICAL: 1, 'CRITICAL-fixable': 1, HIGH: 3, 'HIGH-fixable': 0}}],
    fixable: [{image: 'ghcr.io/bnidp/shop:v1.0.0', id: 'CVE-2026-1', severity: 'CRITICAL', package: 'zlib', installed: '1.0', fixed: '1.1'}]
};

const HOSTILE = '<img src=x onerror=alert(1)><script>alert(1)</script>';

const logs: Lines = {
    limit: 200,
    lines: [
        {time: '2026-12-30T14:00:01Z', source: 'shop-6d5c-abcde', level: 'ERROR', message: HOSTILE, fields: {link: 'javascript:alert(1)', [HOSTILE]: HOSTILE}},
        {time: '2026-12-30T14:00:00Z', source: 'shop-6d5c-abcde', level: 'INFO', message: 'request', fields: {status: '200'}}
    ]
};

// Opens the tab and records what it asks for.
async function open(page: Page, metricsAnswer: (route: Route) => Promise<void>): Promise<{url: string; headers: Record<string, string>}[]> {
    const asked: {url: string; headers: Record<string, string>}[] = [];
    await show(page, 'Metrics & Logs', async route => {
        const url = new URL(route.request().url());
        asked.push({url: url.pathname + url.search, headers: route.request().headers()});
        switch (url.pathname) {
            case '/extensions/kargo/app/metrics':
                await metricsAnswer(route);
                return;
            case '/extensions/kargo/app/logs':
                await answer(200, logs)(route);
                return;
            case '/extensions/kargo/app/vulnerabilities':
                await answer(200, vulnerabilities)(route);
                return;
            default:
                await answer(200, {lines: [], limit: 200})(route);
        }
    });
    return asked;
}

test('shows the metrics, and asks for nothing but a range', async ({page}) => {
    const asked = await open(page, answer(200, metrics));
    const chart = page.getByRole('region', {name: 'Requests by status'});
    await expect(chart.getByRole('row', {name: '2xx'})).toContainText('1.5/s');
    await expect(chart.getByRole('row', {name: '2xx'})).toContainText('9/s');
    await expect(chart.getByRole('row', {name: '5xx'})).toContainText('none');
    await expect(page.getByRole('region', {name: 'Restarts'})).toContainText('Nothing measured in this time.');

    await chart.getByRole('img').press('ArrowLeft');
    await expect(chart.getByRole('status')).toContainText('4/s 2xx');

    await page.getByRole('button', {name: '24h'}).click();
    await expect.poll(() => asked.length).toBe(7);
    const ranged = ['1h', '24h'].flatMap(range => ['events', 'logs', 'metrics'].map(path => `/extensions/kargo/app/${path}?range=${range}`));
    expect(asked.map(request => request.url).sort()).toEqual([...ranged, '/extensions/kargo/app/vulnerabilities'].sort());
    for (const request of asked) {
        expect(request.headers).toMatchObject({'argocd-application-name': 'argocd-system:shop-staging', 'argocd-project-name': 'team-a'});
    }
});

test('shows what a program logs as text', async ({page}) => {
    page.on('dialog', () => {
        throw new Error('a script ran');
    });
    await open(page, answer(200, metrics));
    const section = page.getByRole('region', {name: 'Logs'});
    await expect(section).toContainText(HOSTILE);
    await expect(page.locator('.kargo-ui img, .kargo-ui script')).toHaveCount(0);
    await expect(section.getByRole('link')).toHaveCount(0);

    await section.getByRole('searchbox').fill('status=200');
    await expect(section.getByRole('row')).toHaveCount(2);
    await expect(section).not.toContainText('onerror');
});

test('shows what is found in the image that runs', async ({page}) => {
    await open(page, answer(200, metrics));
    const section = page.getByRole('region', {name: 'Vulnerabilities'});
    await expect(section.getByRole('row', {name: 'ghcr.io/bnidp/shop:v1.0.0'})).toContainText('1, 1 with a fix');
    await expect(section.getByRole('row', {name: 'CVE-2026-1'})).toContainText('zlib');
});

test('says why it shows nothing', async ({page}) => {
    await open(page, answer(403, {code: 'not-a-member', message: 'Only members of the team may do this.', reference: 'ABCD1234'}));
    await expect(page.getByRole('alert')).toContainText('Only members of the team may do this.');
    await expect(page.getByRole('region', {name: 'Logs'})).toContainText('request');
});
