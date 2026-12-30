import {Page, Route, expect, test} from '@playwright/test';
import type {Lines, Metrics, TeamOverview, Vulnerabilities} from '../src/types';
import {answer, show} from './page';

const END = 1798640040;

const metrics: Metrics = {
    team: 'team-a',
    app: 'shop',
    env: 'staging',
    start: END - 3600,
    end: END,
    step: 30,
    pods: ['shop-6d5c-aaaaa', 'shop-6d5c-bbbbb'],
    podCount: 14,
    charts: [
        {
            id: 'requests',
            title: 'Requests by status',
            unit: 'per second',
            perPod: false,
            series: [
                {name: '2xx', points: [{time: END - 60, value: 9}, {time: END - 30, value: 4}, {time: END, value: 1.5}]},
                {name: '5xx', points: [{time: END - 60, value: 0.5}]}
            ]
        },
        {
            id: 'cpu',
            title: 'CPU by pod',
            unit: 'cores',
            perPod: true,
            series: [
                {name: 'requested', points: [{time: END, value: 0.1}]},
                {name: 'shop-6d5c-aaaaa', points: [{time: END, value: 0.2}]},
                {name: 'shop-6d5c-bbbbb', points: [{time: END, value: 0.3}]}
            ]
        },
        {id: 'sent', title: 'Network sent by pod', unit: 'bytes per second', perPod: true, series: [{name: 'shop-6d5c-bbbbb', points: [{time: END, value: 1500}]}]},
        {id: 'restarts', title: 'Restarts by pod', unit: 'count', perPod: true, series: []}
    ]
};

const HOSTILE = '<img src=x onerror=alert(1)><script>alert(1)</script>';

const vulnerabilities: Vulnerabilities = {
    images: [
        {image: 'ghcr.io/bnidp/shop:v1.0.0', scanned: END, found: {CRITICAL: 1, HIGH: 4, 'HIGH-fixable': 1, MEDIUM: 30}, secrets: 2},
        {image: 'ghcr.io/bnidp/shop:v1.1.0', scanned: 0, found: {}, secrets: 0}
    ],
    listed: [
        {image: 'ghcr.io/bnidp/shop:v1.0.0', id: 'CVE-2026-12345', severity: 'CRITICAL', package: 'libc6', installed: '2.41-12', fixed: '', title: HOSTILE},
        {image: 'ghcr.io/bnidp/shop:v1.0.0', id: 'GHSA-6v7p-g79w-8964', severity: 'HIGH', package: 'msgpack', installed: '1.1.2', fixed: '1.2.1', title: 'msgpack: out of bounds read'},
        {image: 'ghcr.io/bnidp/shop:v1.0.0', id: 'CVE-2026-1/../../x', severity: 'HIGH', package: HOSTILE, installed: '1.0', fixed: '', title: ''},
        {image: 'ghcr.io/bnidp/shop:v1.0.0', id: 'CVE-2026-54321', severity: 'MEDIUM', package: 'zlib', installed: '1.3', fixed: '', title: ''}
    ],
    secrets: [{image: 'ghcr.io/bnidp/shop:v1.0.0', rule: 'private-key', severity: 'HIGH', file: HOSTILE}]
};

const overview: TeamOverview = {
    team: 'team-a',
    env: 'staging',
    quotas: [
        {resource: 'pods', used: 28, hard: 30},
        {resource: 'requests.memory', used: 2 ** 30, hard: 4 * 2 ** 30}
    ],
    alerts: [
        {name: 'AppDown', state: 'firing', severity: 'critical', env: 'prod', object: 'shop'},
        {name: 'javascript:alert(1)', state: 'pending', severity: 'warning', env: 'staging', object: HOSTILE}
    ],
    alertCount: 2
};

const logs: Lines = {
    limit: 200,
    lines: [
        {time: '2026-12-30T14:00:01Z', source: 'shop-6d5c-abcde', level: 'ERROR', message: HOSTILE, fields: {link: 'javascript:alert(1)', trace_id: `"}${HOSTILE}`, [HOSTILE]: HOSTILE}},
        {time: '2026-12-30T14:00:00Z', source: 'shop-6d5c-abcde', level: 'INFO', message: 'request', fields: {status: '200', trace_id: '5b8aa5a2d2c872e8321cf37308d69df2'}}
    ]
};

type Asked = {url: string; headers: Record<string, string>}[];

// Opens one view of the tab and records what it asks for.
async function open(page: Page, tab: string, view: string, metricsAnswer: (route: Route) => Promise<void>): Promise<Asked> {
    const asked: Asked = [];
    page.on('dialog', () => {
        throw new Error('a script ran');
    });
    await show(page, tab, async route => {
        const url = new URL(route.request().url());
        asked.push({url: url.pathname.replace('/extensions/kargo/app/', '') + url.search, headers: route.request().headers()});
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
            case '/extensions/kargo/app/overview':
                await answer(200, overview)(route);
                return;
            default:
                await answer(200, {lines: [], limit: 200})(route);
        }
    });
    await page.getByRole('group', {name: 'View'}).getByRole('button', {name: view}).click();
    return asked;
}

const TAB = 'Metrics & Logs';
const urls = (asked: Asked) => asked.map(request => request.url);

test('asks only for the view that is open', async ({page}) => {
    const asked = await open(page, TAB, 'Overview', answer(200, metrics));
    await expect(page.getByRole('region', {name: 'Quota'})).toBeVisible();
    expect(urls(asked)).toEqual(['overview']);

    await page.getByRole('button', {name: 'Metrics'}).click();
    await expect(page.getByRole('region', {name: 'Metrics'})).toContainText('12 more are not drawn');
    await page.getByRole('button', {name: '24h'}).click();
    await expect.poll(() => urls(asked)).toEqual(['overview', 'metrics?range=1h', 'metrics?range=24h']);
    for (const request of asked) {
        expect(request.headers).toMatchObject({'argocd-application-name': 'argocd-system:shop-staging', 'argocd-project-name': 'team-a'});
    }
});

test('asks for the pods of one resource', async ({page}) => {
    const asked = await open(page, `${TAB} of ReplicaSet`, 'Logs', answer(200, metrics));
    await expect(page.getByRole('region', {name: 'Logs', exact: true})).toContainText('request');
    expect(urls(asked)).toEqual(['metrics?range=1h&kind=ReplicaSet&name=shop-6d5c', 'logs?range=1h&kind=ReplicaSet&name=shop-6d5c']);
    await expect(page.getByRole('button', {name: 'Overview'})).toHaveCount(0);
});

test('shows the metrics, with one colour for a pod', async ({page}) => {
    await open(page, TAB, 'Metrics', answer(200, metrics));
    const chart = page.getByRole('region', {name: 'Requests by status'});
    await expect(chart.getByRole('row', {name: '2xx'})).toContainText('1.5/s');
    await expect(chart.getByRole('row', {name: '2xx'})).toContainText('9/s');
    await expect(chart.getByRole('row', {name: '5xx'})).toContainText('none');
    await expect(page.getByRole('region', {name: 'Restarts'})).toContainText('Nothing measured in this time.');

    const key = (title: string) => page.getByRole('region', {name: title}).getByRole('row', {name: 'bbbbb'}).locator('i');
    await expect(key('CPU by pod')).toHaveClass(/kargo-ui__series--2/);
    await expect(key('Network sent')).toHaveClass(/kargo-ui__series--2/);
    await expect(page.getByRole('region', {name: 'CPU by pod'}).getByRole('row', {name: 'requested'}).locator('i')).toHaveClass(/kargo-ui__series--limit/);
    await expect(page.getByRole('region', {name: 'Network sent'})).toContainText('1.5 kB/s');

    await chart.getByRole('img').press('ArrowLeft');
    await expect(chart.getByRole('status')).toContainText('4/s 2xx');
});

test('shows what a program logs as text, and searches in the store', async ({page}) => {
    const asked = await open(page, TAB, 'Logs', answer(200, metrics));
    const section = page.getByRole('region', {name: 'Logs', exact: true});
    await expect(section).toContainText(HOSTILE);
    await expect(page.locator('.kargo-ui img, .kargo-ui script')).toHaveCount(0);
    // To a trace, and only from an ID that is one.
    await expect(section.getByRole('link')).toHaveCount(1);
    await expect(section.getByRole('link')).toHaveAttribute('href', /^https:\/\/grafana\.lab\.localhost\/explore\?.*5b8aa5a2d2c872e8321cf37308d69df2/);

    await section.getByRole('searchbox').fill(' a "b" | c&range=7d ');
    await section.getByRole('searchbox').press('Enter');
    await section.getByRole('combobox').selectOption({label: 'Errors'});
    await expect.poll(() => urls(asked).slice(2)).toEqual([
        'logs?range=1h&text=a+%22b%22+%7C+c%26range%3D7d',
        'logs?range=1h&text=a+%22b%22+%7C+c%26range%3D7d&level=error'
    ]);
});

test('shows the alerts and the quota of the team', async ({page}) => {
    await open(page, TAB, 'Overview', answer(200, metrics));
    const alerts = page.getByRole('region', {name: 'Alerts'});
    await expect(alerts.getByRole('link', {name: 'AppDown'})).toHaveAttribute('href', 'https://github.com/bnidp/platform/blob/main/docs/runbook.md#appdown');
    await expect(alerts.getByRole('row', {name: 'pending'})).toContainText(HOSTILE);
    await expect(alerts.getByRole('link')).toHaveCount(1);
    const quota = page.getByRole('region', {name: 'Quota'});
    await expect(quota.getByRole('row', {name: 'Pods'})).toContainText('93 %, nearly used up');
    await expect(quota.getByRole('row', {name: 'Memory, requests'})).toContainText('1 GiB of 4 GiB');
});

test('lists what is found in the images that run, by the severities somebody chooses', async ({page}) => {
    await open(page, TAB, 'Vulnerabilities', answer(200, metrics));
    const section = page.getByRole('region', {name: 'Vulnerabilities', exact: true});
    await expect(section.getByRole('row', {name: /^ghcr.io\/bnidp\/shop:v1.0.0/})).toContainText('4, 1 with a fix');
    await expect(section.getByRole('row', {name: /^ghcr.io\/bnidp\/shop:v1.1.0/})).toContainText('not yet');
    await expect(section).toContainText('These are the 3 most urgent of 5.');

    const rows = section.getByRole('table', {name: 'Vulnerabilities by name'}).locator('tbody').getByRole('row');
    await expect(rows.nth(0)).toContainText('critical');
    await expect(rows.nth(0)).toContainText('no fix yet');
    await expect(rows.nth(0).getByRole('link', {name: 'CVE-2026-12345'})).toHaveAttribute('href', 'https://nvd.nist.gov/vuln/detail/CVE-2026-12345');
    await expect(rows.nth(1)).toContainText('1.2.1');
    await expect(rows.nth(1).getByRole('link', {name: 'GHSA-6v7p-g79w-8964'})).toHaveAttribute('href', 'https://github.com/advisories/GHSA-6v7p-g79w-8964');

    await section.getByRole('checkbox', {name: 'high'}).uncheck();
    await section.getByRole('checkbox', {name: 'medium'}).check();
    await expect(rows).toHaveCount(2);
    await expect(rows.nth(1)).toContainText('CVE-2026-54321');
    await expect(section).toContainText('These are the 2 most urgent of 31.');
});

test('shows what a scan says as text, and links no ID it does not know', async ({page}) => {
    await open(page, TAB, 'Vulnerabilities', answer(200, metrics));
    const strange = page.getByRole('region', {name: 'Vulnerabilities', exact: true}).getByRole('row', {name: 'CVE-2026-1/../../x'});
    await expect(strange).toContainText(HOSTILE);
    await expect(strange.getByRole('link')).toHaveCount(0);
    const secrets = page.getByRole('region', {name: 'Secrets in the image'});
    await expect(secrets.getByRole('row', {name: 'private-key'})).toContainText(HOSTILE);
    await expect(secrets).toContainText('These are 1 of 2.');
    await expect(page.locator('.kargo-ui img, .kargo-ui script')).toHaveCount(0);
});

test('says why it shows nothing', async ({page}) => {
    await open(page, TAB, 'Metrics', answer(403, {code: 'not-a-member', message: 'Only members of the team may do this.', reference: 'ABCD1234'}));
    await expect(page.getByRole('alert')).toContainText('Only members of the team may do this.');
    await page.getByRole('button', {name: 'Logs'}).click();
    await expect(page.getByRole('region', {name: 'Logs', exact: true})).toContainText('request');
});
