// The answers of kargo-bridge (bridge/pipeline.go).

export interface Overview {
    project: string;
    app: string;
    mayAct: boolean;
    pipelines: Pipeline[];
}

export interface Pipeline {
    app: string;
    warehouse: Warehouse;
    versions: Version[];
    stages: Stage[];
    history: Promotion[];
}

export interface Warehouse {
    name: string;
    ready: boolean;
    message: string;
    checkedAt: string | null;
}

export interface Version {
    freight: string;
    label: string;
    discoveredAt: string;
    images: Image[];
    commits: Commit[];
    verifiedIn: string[];
}

export interface Image {
    repo: string;
    tag: string;
    digest: string;
    url: string;
}

export interface Commit {
    repo: string;
    id: string;
    tag: string;
    message: string;
    url: string;
    releaseUrl: string;
}

export interface Stage {
    name: string;
    env: string;
    automatic: boolean;
    held: boolean;
    approval: boolean;
    upstream: string[];
    freight: string;
    health: string;
    message: string;
    available: string[];
    active: Promotion[];
}

export interface Promotion {
    name: string;
    stage: string;
    env: string;
    freight: string;
    label: string;
    phase: string;
    message: string;
    actor: string;
    abortedBy: string;
    createdAt: string;
    finishedAt: string | null;
    steps: Step[];
    pullRequest: PullRequest | null;
}

export interface Step {
    name: string;
    uses: string;
    status: string;
    message: string;
    startedAt: string | null;
    finishedAt: string | null;
}

export interface PullRequest {
    url: string;
    number: number;
    state: 'waiting' | 'merging' | 'merged' | 'closed' | 'left';
}

// What the extension needs of an Argo CD Application.
export interface Application {
    metadata: {name: string; namespace: string};
    spec: {project: string};
}

// The manifest of a resource, of which the extension needs only the name.
export interface Resource {
    kind: string;
    metadata: {name: string};
}

export interface Quota {
    resource: string;
    used: number;
    hard: number;
}

export interface Alert {
    name: string;
    state: string;
    severity: string;
    env: string;
    object: string;
}

export interface TeamOverview {
    team: string;
    env: string;
    quotas: Quota[];
    alerts: Alert[];
    alertCount: number;
}

export interface Point {
    time: number;
    value: number;
}

export interface Series {
    name: string;
    points: Point[];
}

export interface Chart {
    id: string;
    title: string;
    unit: string;
    perPod: boolean; // a series is named after its pod, but for the one to compare with
    series: Series[];
}

export interface Metrics {
    team: string;
    app: string;
    env: string;
    start: number;
    end: number;
    step: number;
    pods: string[]; // those with a line
    podCount: number;
    charts: Chart[];
}

export interface Line {
    time: string;
    source: string;
    level: string;
    message: string;
    fields: Record<string, string>;
}

export interface ScannedImage {
    image: string;
    scanned: number;
    found: Partial<Record<string, number>>;
    secrets: number;
}

export interface Vulnerability {
    image: string;
    id: string;
    severity: string;
    package: string;
    installed: string;
    fixed: string;
    title: string;
}

// Where something looks like a secret. What it is, nobody tells the bridge.
export interface Secret {
    image: string;
    rule: string;
    severity: string;
    file: string;
}

export interface Vulnerabilities {
    images: ScannedImage[];
    listed: Vulnerability[];
    secrets: Secret[];
}

export interface Lines {
    lines: Line[];
    limit: number;
}
