import {buildSync} from 'esbuild';
import {Page, Route, expect, test} from '@playwright/test';
import type {Overview} from '../src/types';
import {overview, promotion} from './fixtures';

const ORIGIN = 'http://argocd.test';
const EXTENSION = 'dist/extension-kargo.js';

const host = buildSync({
    entryPoints: ['tests/host.tsx'],
    bundle: true,
    write: false,
    format: 'iife',
    define: {'process.env.NODE_ENV': '"production"'}
}).outputFiles[0]?.text;

interface Change {
    path: string;
    headers: Record<string, string>;
    body: unknown;
}

function answer(status: number, body: object): (route: Route) => Promise<void> {
    return route => route.fulfill({status, headers: {'Content-Type': 'application/json'}, body: JSON.stringify(body)});
}

// Opens the extension with `get` as the answer of the bridge, and records what the page changes.
async function open(page: Page, get: (route: Route) => Promise<void>): Promise<Change[]> {
    if (host === undefined) {
        throw new Error('tests/host.tsx was not built');
    }
    const changes: Change[] = [];
    await page.route(`${ORIGIN}/**`, route => route.fulfill({contentType: 'text/html', body: '<!doctype html><html lang="en"><base href="/"><title>Argo CD</title></html>'}));
    await page.route(`${ORIGIN}/extensions/kargo/**`, async route => {
        const request = route.request();
        if (request.method() === 'GET') {
            await get(route);
            return;
        }
        changes.push({path: new URL(request.url()).pathname, headers: request.headers(), body: request.postDataJSON()});
        await answer(200, {promotion: 'created'})(route);
    });
    await page.goto(ORIGIN);
    await page.addScriptTag({content: host});
    await page.addScriptTag({path: EXTENSION});
    await page.evaluate('window.showExtensions()');
    return changes;
}

const shows = (body: Overview) => answer(200, body);

test('promotes to prod only after a confirmation that explains the pull request', async ({page}) => {
    const changes = await open(page, shows(overview({}, [])));
    await page.getByRole('region', {name: 'Stage prod'}).getByRole('button', {name: 'Promote v2.0.0'}).press('Enter');
    const dialog = page.getByRole('dialog', {name: 'Promote v2.0.0 to prod?'});
    await expect(dialog).toContainText('Nothing changes in prod until your team approves and merges it');

    // A second Enter lands on Cancel.
    await expect(dialog.getByRole('button', {name: 'Cancel'})).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
    expect(changes).toEqual([]);

    await page.getByRole('region', {name: 'Stage prod'}).getByRole('button', {name: 'Promote v2.0.0'}).click();
    await dialog.getByRole('button', {name: 'Open the pull request'}).click();
    await expect(dialog).toBeHidden();
    expect(changes).toHaveLength(1);
    expect(changes[0]).toMatchObject({
        path: '/extensions/kargo/promotions',
        body: {stage: 'shop-prod', freight: 'new'},
        headers: {
            'content-type': 'application/json',
            'argocd-application-name': 'argocd-system:shop-staging',
            'argocd-project-name': 'team-a'
        }
    });
});

test('shows a pull request that waits, and what an abort leaves behind', async ({page}) => {
    const waiting = promotion({});
    const changes = await open(page, shows(overview({active: [waiting]}, [waiting])));
    const prod = page.getByRole('region', {name: 'Stage prod'});
    await expect(prod.getByRole('link', {name: 'Pull request #7'})).toHaveAttribute('href', 'https://github.com/bnidp/gitops/pull/7');
    await expect(prod).toContainText('review and merge it on GitHub to deploy');
    await expect(page.getByRole('button', {name: 'v2.0.0 waits for approval for prod'})).toBeVisible();
    await expect(page.getByRole('button', {name: /^Promote .* to prod$/})).toHaveCount(0);

    await prod.getByRole('button', {name: 'Abort'}).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog).toContainText('The pull request stays open.');
    await dialog.getByRole('button', {name: 'Abort the promotion'}).click();
    await expect(dialog).toBeHidden();
    expect(changes[0]).toMatchObject({path: '/extensions/kargo/promotions/abort', body: {promotion: 'shop-prod.1'}});
});

test('shows why a promotion failed and offers a retry', async ({page}) => {
    const failed = promotion({
        phase: 'Failed',
        message: 'pull request 7 was closed without being merged',
        pullRequest: {url: 'https://github.com/bnidp/gitops/pull/7', number: 7, state: 'closed'}
    });
    await open(page, shows(overview({}, [failed])));
    const prod = page.getByRole('region', {name: 'Stage prod'});
    await expect(prod).toContainText('was closed without being merged');
    await prod.getByRole('button', {name: 'Retry v2.0.0 to prod'}).click();
    await expect(page.getByRole('dialog', {name: 'Promote v2.0.0 to prod?'})).toBeVisible();
});

test('compares staging and prod with links to what is in between', async ({page}) => {
    await open(page, shows(overview({}, [])));
    const row = page.getByRole('row', {name: /^github.com\/bnidp\/shop/});
    await expect(row).toContainText('v2.0.0');
    await expect(row).toContainText('v1.0.0');
    await expect(row.getByRole('link')).toHaveAttribute('href', 'https://github.com/bnidp/shop/compare/aaaaaaaa...bbbbbbbb');
});

test('offers no action to somebody outside the team', async ({page}) => {
    const waiting = promotion({});
    await open(page, shows({...overview({active: [waiting]}, [waiting]), mayAct: false}));
    await expect(page.getByText('Only members of team team-a can promote.')).toBeVisible();
    await expect(page.getByRole('button', {name: /Promote|Abort|Check now/})).toHaveCount(0);
});

test('treats text and links from Kargo as untrusted', async ({page}) => {
    const hostile = promotion({
        phase: 'Failed',
        actor: '<img src=x onerror=alert(1)>',
        steps: [{name: 'x', uses: 'http', status: 'Failed', message: '<script>alert(1)</script>', startedAt: null, finishedAt: null}],
        pullRequest: {url: 'javascript:alert(1)', number: 7, state: 'closed'}
    });
    page.on('dialog', () => {
        throw new Error('a script ran');
    });
    await open(page, shows(overview({}, [hostile])));
    await expect(page.getByText('<script>alert(1)</script>')).toBeVisible();
    await expect(page.getByText('Pull request #7')).toBeVisible();
    await expect(page.getByRole('link', {name: 'Pull request #7'})).toHaveCount(0);
    await expect(page.locator('.kargo-ui img, .kargo-ui script')).toHaveCount(0);
});

test('says what is wrong, and recovers', async ({page}) => {
    let broken = true;
    await open(page, route =>
        broken
            ? answer(502, {code: 'unavailable', message: 'Kargo did not answer as expected. Try again in a moment.', reference: 'ABCD1234'})(route)
            : shows(overview({}, []))(route)
    );
    const alert = page.getByRole('alert');
    await expect(alert).toContainText('Kargo did not answer as expected');
    await expect(alert).toContainText('ABCD1234');
    broken = false;
    await alert.getByRole('button', {name: 'Try again'}).click();
    await expect(page.getByRole('heading', {name: 'shop', exact: true})).toBeVisible();
    await expect(alert).toBeHidden();
});

test('explains a refusal by Argo CD itself', async ({page}) => {
    await open(page, route => route.fulfill({status: 401, contentType: 'text/plain; charset=utf-8', body: 'Unauthorized extension request'}));
    await expect(page.getByRole('alert')).toContainText('Argo CD did not allow this');
});

test('shows an app that was never released', async ({page}) => {
    const empty = overview({freight: '', available: []}, []);
    const pipelines = empty.pipelines.map(pipeline => ({...pipeline, versions: [], stages: pipeline.stages.map(stage => ({...stage, freight: '', available: []}))}));
    await open(page, shows({...empty, pipelines}));
    await expect(page.getByText('Kargo found no version.')).toBeVisible();
    await expect(page.getByRole('button', {name: 'No version released yet'})).toBeVisible();
});
