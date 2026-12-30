import type {Overview, Promotion, Stage, Version} from '../src/types';

const TIME = '2026-12-29T17:25:19Z';

export function version(label: string, freight: string, commit: string): Version {
    return {
        freight,
        label,
        discoveredAt: TIME,
        images: [{repo: 'ghcr.io/bnidp/shop', tag: label, digest: `sha256:${commit.repeat(8)}`, url: 'https://ghcr.io/bnidp/shop'}],
        commits: [
            {
                repo: 'https://github.com/bnidp/shop',
                id: commit,
                tag: label,
                message: `Release ${label}`,
                url: `https://github.com/bnidp/shop/commit/${commit}`,
                releaseUrl: `https://github.com/bnidp/shop/releases/tag/${label}`
            },
            {
                repo: 'https://github.com/bnidp/platform',
                id: 'cccccccc',
                tag: '',
                message: 'refuse the values from before in charts/app',
                url: 'https://github.com/bnidp/platform/commit/cccccccc',
                releaseUrl: ''
            }
        ],
        verifiedIn: ['shop-staging']
    };
}

export function promotion(changes: Partial<Promotion>): Promotion {
    return {
        name: 'shop-prod.1',
        stage: 'shop-prod',
        env: 'prod',
        freight: 'new',
        label: 'v2.0.0',
        phase: 'Running',
        message: '',
        actor: 'alice',
        abortedBy: '',
        createdAt: TIME,
        finishedAt: null,
        steps: [
            {name: 'open-pr', uses: 'git-open-pr', status: 'Succeeded', message: '', startedAt: TIME, finishedAt: TIME},
            {name: 'wait-for-pr', uses: 'git-wait-for-pr', status: 'Running', message: '', startedAt: TIME, finishedAt: null}
        ],
        pullRequest: {url: 'https://github.com/bnidp/gitops/pull/7', number: 7, state: 'waiting'},
        ...changes
    };
}

export function stage(changes: Partial<Stage>): Stage {
    return {
        name: 'shop-staging',
        env: 'staging',
        automatic: true,
        held: false,
        approval: false,
        upstream: [],
        freight: 'new',
        health: 'Healthy',
        message: '',
        available: ['new', 'old'],
        active: [],
        ...changes
    };
}

// Staging runs v2.0.0 and prod v1.0.0; `prod` and `history` change what happens in prod.
export function overview(prod: Partial<Stage>, history: Promotion[]): Overview {
    return {
        project: 'team-a',
        app: 'shop',
        mayAct: true,
        pipelines: [
            {
                app: 'shop',
                warehouse: {name: 'shop', ready: true, message: '', checkedAt: TIME},
                versions: [version('v2.0.0', 'new', 'bbbbbbbb'), version('v1.0.0', 'old', 'aaaaaaaa')],
                stages: [stage({}), stage({name: 'shop-prod', env: 'prod', automatic: false, approval: true, upstream: ['shop-staging'], freight: 'old', ...prod})],
                history
            }
        ]
    };
}
