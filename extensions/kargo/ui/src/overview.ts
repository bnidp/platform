import * as React from 'react';
import {BridgeError, getOverview} from './api';
import {Application, Overview} from './types';

const BUSY_MS = 4000;
const IDLE_MS = 20000;

export interface Loaded {
    overview: Overview | null;
    error: BridgeError | null;
}

export function asBridgeError(error: unknown): BridgeError {
    return error instanceof BridgeError ? error : new BridgeError('unexpected', 'Something went wrong in this page. Reload it.', String(error));
}

function isBusy(overview: Overview | null): boolean {
    return overview !== null && overview.pipelines.some(pipeline => pipeline.stages.some(stage => stage.active.length > 0));
}

// One poller per Application, shared by the status item and the tab. It runs only while somebody looks.
class Poller {
    private state: Loaded = {overview: null, error: null};
    private readonly listeners = new Set<() => void>();
    private timer = 0;
    private latest = 0;
    private readonly app: Application;

    constructor(app: Application) {
        this.app = app;
    }

    readonly read = (): Loaded => this.state;

    readonly subscribe = (listener: () => void): (() => void) => {
        this.listeners.add(listener);
        if (this.listeners.size === 1) {
            document.addEventListener('visibilitychange', this.onVisible);
            void this.load();
        }
        return () => {
            this.listeners.delete(listener);
            if (this.listeners.size === 0) {
                document.removeEventListener('visibilitychange', this.onVisible);
                window.clearTimeout(this.timer);
            }
        };
    };

    readonly load = async (): Promise<void> => {
        window.clearTimeout(this.timer);
        const request = ++this.latest;
        const result = await getOverview(this.app).then(
            (overview): Loaded => ({overview, error: null}),
            // What was true a moment ago stays visible next to the error.
            (error: unknown): Loaded => ({overview: this.state.overview, error: asBridgeError(error)})
        );
        if (request !== this.latest) {
            return;
        }
        this.state = result;
        this.listeners.forEach(listener => {
            listener();
        });
        if (this.listeners.size > 0 && !document.hidden) {
            this.timer = window.setTimeout(() => void this.load(), isBusy(result.overview) ? BUSY_MS : IDLE_MS);
        }
    };

    private readonly onVisible = (): void => {
        if (!document.hidden) {
            void this.load();
        }
    };
}

const pollers = new Map<string, Poller>();

function pollerFor(app: Application): Poller {
    const key = `${app.metadata.namespace}/${app.metadata.name}/${app.spec.project}`;
    const known = pollers.get(key);
    if (known) {
        return known;
    }
    const poller = new Poller(app);
    pollers.set(key, poller);
    return poller;
}

export function useOverview(app: Application): Loaded & {reload: () => Promise<void>} {
    const poller = pollerFor(app);
    const loaded = React.useSyncExternalStore(poller.subscribe, poller.read);
    return {...loaded, reload: poller.load};
}
