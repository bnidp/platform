import {Commit, Image, Pipeline, Promotion, Stage, Version} from './types';

export type Tone = 'good' | 'bad' | 'busy' | 'wait' | 'idle';

export interface Summary {
    tone: Tone;
    text: string;
}

const FAILED = ['Failed', 'Errored'];

export function hasFailed(promotion: {phase: string}): boolean {
    return FAILED.includes(promotion.phase);
}

export function toneOfPhase(phase: string): Tone {
    switch (phase) {
        case 'Succeeded':
            return 'good';
        case 'Failed':
        case 'Errored':
            return 'bad';
        case 'Running':
            return 'busy';
        case 'Pending':
            return 'wait';
        default:
            return 'idle';
    }
}

export function toneOfHealth(health: string): Tone {
    switch (health) {
        case 'Healthy':
            return 'good';
        case 'Unhealthy':
            return 'bad';
        case 'Progressing':
            return 'busy';
        default:
            return 'idle';
    }
}

export function versionOf(pipeline: Pipeline, freight: string): Version | undefined {
    return pipeline.versions.find(version => version.freight === freight);
}

// The newest version that may go to the stage and is newer than what runs there. Versions are newest first.
export function nextFor(pipeline: Pipeline, stage: Stage): Version | undefined {
    const current = pipeline.versions.findIndex(version => version.freight === stage.freight);
    const candidate = pipeline.versions.findIndex(version => stage.available.includes(version.freight));
    return candidate >= 0 && (current < 0 || candidate < current) ? pipeline.versions[candidate] : undefined;
}

export function isOlder(pipeline: Pipeline, stage: Stage, freight: string): boolean {
    const position = (name: string) => pipeline.versions.findIndex(version => version.freight === name);
    return stage.freight !== '' && position(freight) > position(stage.freight);
}

export function lastOf(pipeline: Pipeline, stage: Stage): Promotion | undefined {
    return pipeline.history.find(promotion => promotion.stage === stage.name);
}

// One line for the whole pipeline: what runs now first, then what went wrong, then what waits.
export function summarize(pipeline: Pipeline): Summary {
    const active = pipeline.stages.flatMap(stage => stage.active);
    const review = active.find(promotion => promotion.pullRequest?.state === 'waiting');
    if (review) {
        return {tone: 'wait', text: `${review.label} waits for approval for ${review.env}`};
    }
    if (active[0]) {
        return {tone: 'busy', text: `Promoting ${active[0].label} to ${active[0].env}`};
    }
    const failed = pipeline.stages.map(stage => lastOf(pipeline, stage)).find(last => last !== undefined && hasFailed(last));
    if (failed) {
        return {tone: 'bad', text: `Promotion of ${failed.label} to ${failed.env} failed`};
    }
    if (pipeline.versions.length === 0) {
        return {tone: 'idle', text: 'No version released yet'};
    }
    for (const stage of pipeline.stages) {
        const next = nextFor(pipeline, stage);
        if (next) {
            return {tone: 'wait', text: `${next.label} is ready for ${stage.env}`};
        }
    }
    return {tone: 'good', text: 'Every stage has the newest version'};
}

export interface Difference {
    name: string;
    left: string;
    right: string;
    compareUrl: string;
}

function shortRepo(repo: string): string {
    return repo.replace(/^https:\/\//, '');
}

function commitText(commit: Commit | undefined): string {
    return commit === undefined ? 'none' : commit.tag || commit.id.slice(0, 7);
}

function imageText(image: Image | undefined): string {
    return image === undefined ? 'none' : `${image.tag} (${image.digest.slice(7, 19)})`;
}

// What differs between two versions, with GitHub's own page for what is in between (older...newer).
export function differences(left: Version, right: Version): Difference[] {
    const images = [...new Set([...left.images, ...right.images].map(image => image.repo))].flatMap(repo => {
        const [a, b] = [left, right].map(version => version.images.find(image => image.repo === repo));
        return a?.digest === b?.digest ? [] : [{name: repo, left: imageText(a), right: imageText(b), compareUrl: ''}];
    });
    const commits = [...new Set([...left.commits, ...right.commits].map(commit => commit.repo))].flatMap(repo => {
        const [a, b] = [left, right].map(version => version.commits.find(commit => commit.repo === repo));
        if (a?.id === b?.id) {
            return [];
        }
        const [older, newer] = left.discoveredAt < right.discoveredAt ? [a, b] : [b, a];
        const compareUrl = older && newer ? `${repo}/compare/${older.id}...${newer.id}` : '';
        return [{name: shortRepo(repo), left: commitText(a), right: commitText(b), compareUrl}];
    });
    return [...images, ...commits];
}

const STEP_LABELS: Partial<Record<string, string>> = {
    'argocd-update': 'Wait until Argo CD runs it and it is healthy',
    'compose-output': 'Prepare the values',
    fail: 'Check the result',
    delete: 'Remove the previous release',
    'file-write': 'Write the release',
    'git-clone': 'Fetch the deployment repository',
    'git-commit': 'Commit the release',
    'git-merge-pr': 'Merge the pull request when its checks pass',
    'git-open-pr': 'Open the pull request',
    'git-push': 'Push the release',
    'git-wait-for-pr': 'Wait for the pull request to be merged',
    http: 'Wait for an external service'
};

export function stepLabel(uses: string): string {
    return STEP_LABELS[uses] ?? uses;
}

// A page about a vulnerability, or none: an ID is text from a scan, and only these two forms lead anywhere.
export function advisoryUrl(id: string): string | undefined {
    if (/^CVE-[0-9]{4}-[0-9]{4,10}$/.test(id)) {
        return `https://nvd.nist.gov/vuln/detail/${id}`;
    }
    return /^GHSA(-[23456789cfghjmpqrvwx]{4}){3}$/.test(id) ? `https://github.com/advisories/${id}` : undefined;
}

// Every alert has a section of its name, which CI checks. A name of another form leads nowhere.
export function runbookUrl(alert: string): string | undefined {
    return /^[A-Za-z]+$/.test(alert) ? `https://github.com/bnidp/platform/blob/main/docs/runbook.md#${alert.toLowerCase()}` : undefined;
}

const LINK_HOSTS = ['github.com', 'ghcr.io'];

// Links come from Kargo and are not trusted: https to the two hosts we know, or no link at all.
export function safeUrl(raw: string): string | undefined {
    if (!URL.canParse(raw)) {
        return undefined;
    }
    const url = new URL(raw);
    return url.protocol === 'https:' && LINK_HOSTS.includes(url.host) && url.username === '' ? url.href : undefined;
}
