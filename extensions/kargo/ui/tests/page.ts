import {buildSync} from 'esbuild';
import {Page, Route} from '@playwright/test';

const ORIGIN = 'http://argocd.test';
const EXTENSION = 'dist/extension-kargo.js';

const host = buildSync({
    entryPoints: ['tests/host.tsx'],
    bundle: true,
    write: false,
    format: 'iife',
    define: {'process.env.NODE_ENV': '"production"'}
}).outputFiles[0]?.text;

export function answer(status: number, body: object): (route: Route) => Promise<void> {
    return route => route.fulfill({status, headers: {'Content-Type': 'application/json'}, body: JSON.stringify(body)});
}

// Opens one view of the extension, with `bridge` as its backend.
export async function show(page: Page, view: string, bridge: (route: Route) => Promise<void>): Promise<void> {
    if (host === undefined) {
        throw new Error('tests/host.tsx was not built');
    }
    await page.route(`${ORIGIN}/**`, route => route.fulfill({contentType: 'text/html', body: '<!doctype html><html lang="en"><base href="/"><title>Argo CD</title></html>'}));
    await page.route(`${ORIGIN}/extensions/kargo/**`, bridge);
    await page.goto(ORIGIN);
    await page.addScriptTag({content: host});
    await page.addScriptTag({path: EXTENSION});
    await page.evaluate(`window.showExtensions(${JSON.stringify(view)})`);
}
