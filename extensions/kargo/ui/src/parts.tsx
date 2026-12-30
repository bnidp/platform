import * as React from 'react';
import {BridgeError} from './api';
import {Tone, advisoryUrl, safeUrl} from './model';

const ICONS: Record<Tone, string> = {
    good: 'fa-check-circle',
    bad: 'fa-times-circle',
    busy: 'fa-circle-notch fa-spin',
    wait: 'fa-clock',
    idle: 'fa-minus-circle'
};

// The text always says what the colour says.
export function Status(props: {tone: Tone; text: string}) {
    return (
        <span className='kargo-ui__status'>
            <i aria-hidden='true' className={`fa ${ICONS[props.tone]} kargo-ui__tone--${props.tone}`} />
            <span>{props.text}</span>
        </span>
    );
}

export function NewTabLink(props: {url: string | undefined; site: string; children: React.ReactNode}) {
    return props.url === undefined ? (
        <span>{props.children}</span>
    ) : (
        <a href={props.url} target='_blank' rel='noopener noreferrer'>
            {props.children}
            <i aria-hidden='true' className='fa fa-external-link-alt kargo-ui__external' />
            <span className='kargo-ui__hidden'> (opens {props.site} in a new tab)</span>
        </a>
    );
}

export function SafeLink(props: {url: string; children: React.ReactNode}) {
    return (
        <NewTabLink url={safeUrl(props.url)} site='GitHub'>
            {props.children}
        </NewTabLink>
    );
}

export function AdvisoryLink(props: {id: string}) {
    return (
        <NewTabLink url={advisoryUrl(props.id)} site='the description'>
            {props.id}
        </NewTabLink>
    );
}

const UNITS: [Intl.RelativeTimeFormatUnit, number][] = [
    ['day', 86400],
    ['hour', 3600],
    ['minute', 60],
    ['second', 1]
];
const relative = new Intl.RelativeTimeFormat('en', {numeric: 'auto'});

function ago(time: string): string {
    const seconds = Math.min(0, Math.round((Date.parse(time) - Date.now()) / 1000));
    const [unit, size] = UNITS.find(([, length]) => -seconds >= length) ?? ['second', 1];
    return relative.format(Math.ceil(seconds / size), unit);
}

export function Time(props: {time: string}) {
    return (
        <time dateTime={props.time} title={new Date(props.time).toLocaleString()}>
            {ago(props.time)}
        </time>
    );
}

export function duration(from: string, to: string): string {
    const seconds = Math.max(0, Math.round((Date.parse(to) - Date.parse(from)) / 1000));
    const minutes = Math.floor(seconds / 60);
    return minutes === 0 ? `${seconds} s` : minutes < 60 ? `${minutes} min ${seconds % 60} s` : `${Math.floor(minutes / 60)} h ${minutes % 60} min`;
}

export function ErrorNotice(props: {error: BridgeError; retry: () => void}) {
    return (
        <div className='kargo-ui__notice kargo-ui__notice--bad' role='alert'>
            <i aria-hidden='true' className='fa fa-exclamation-triangle kargo-ui__tone--bad' />
            <div className='kargo-ui__grow'>
                {props.error.message}
                {props.error.reference !== '' && <div className='kargo-ui__muted'>Reference for the platform team: {props.error.reference}</div>}
            </div>
            <button type='button' className='argo-button argo-button--base-o' onClick={props.retry}>
                Try again
            </button>
        </div>
    );
}

export function Loading() {
    return (
        <div className='kargo-ui__empty' role='status'>
            <Status tone='busy' text='Loading…' />
        </div>
    );
}

// An error in this extension must not take the page of Argo CD with it.
export class Boundary extends React.Component<{children: React.ReactNode}, {failed: boolean}> {
    override state = {failed: false};

    static getDerivedStateFromError(): {failed: boolean} {
        return {failed: true};
    }

    override render(): React.ReactNode {
        return this.state.failed ? (
            <div className='kargo-ui__notice kargo-ui__notice--bad' role='alert'>
                This view failed. Reload the page; the rest of Argo CD is not affected.
            </div>
        ) : (
            this.props.children
        );
    }
}
