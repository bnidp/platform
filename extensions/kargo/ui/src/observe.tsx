import * as React from 'react';
import {RANGES, Range} from './api';
import {ChartCard} from './chart';
import {LinesSection} from './lines';
import {ErrorNotice, Loading} from './parts';
import {TeamSection} from './team';
import {Application, Metrics, Resource} from './types';
import {Target, useAnswer} from './use-answer';
import {VulnerabilitiesSection} from './vulnerabilities';

const GRAFANA = 'https://grafana.lab.localhost/d/team';

function MetricsSection(props: {target: Target; range: Range; round: number}) {
    const {value, error, reload} = useAnswer<Metrics>(props.target, 'metrics', {range: props.range}, props.round);
    return (
        <section className='kargo-ui__pipeline' aria-label='Metrics'>
            <div className='kargo-ui__bar'>
                <h3 className='kargo-ui__grow'>Metrics</h3>
                {value && (
                    <a href={`${GRAFANA}?${new URLSearchParams({'var-team': value.team, 'var-env': value.env, 'var-app': value.app}).toString()}`} target='_blank' rel='noopener noreferrer'>
                        Open in Grafana
                        <i aria-hidden='true' className='fa fa-external-link-alt kargo-ui__external' />
                    </a>
                )}
            </div>
            {error && <ErrorNotice error={error} retry={reload} />}
            {!value && !error && <Loading />}
            {value && value.podCount > value.pods.length && (
                <p className='kargo-ui__muted'>
                    The {value.pods.length} pods that used the most CPU in this time have a line. {value.podCount - value.pods.length} more are not drawn.
                </p>
            )}
            {value && (
                <div className='kargo-ui__charts'>
                    {value.charts.map(chart => (
                        <ChartCard key={chart.id} chart={chart} metrics={value} />
                    ))}
                </div>
            )}
        </section>
    );
}

export function hasWorkload(app: Application): boolean {
    return app.spec.project !== 'default' && app.metadata.name !== `${app.spec.project}-pipelines`;
}

const VIEWS = ['Overview', 'Metrics', 'Logs', 'Events', 'Vulnerabilities'] as const;
type View = (typeof VIEWS)[number];
const RANGED: View[] = ['Metrics', 'Logs', 'Events'];

function Choice<T extends string>(props: {label: string; choices: readonly T[]; chosen: T; choose: (choice: T) => void}) {
    return (
        <div className='kargo-ui__choice' role='group' aria-label={props.label}>
            {props.choices.map(choice => (
                <button
                    key={choice}
                    type='button'
                    aria-pressed={choice === props.chosen}
                    className={`argo-button argo-button--base${choice === props.chosen ? '' : '-o'}`}
                    onClick={() => {
                        props.choose(choice);
                    }}>
                    {choice}
                </button>
            ))}
        </div>
    );
}

// Only the view that is open asks for something.
function Views(props: {target: Target; views: readonly View[]; first: View}) {
    const [view, setView] = React.useState<View>(props.first);
    const [range, setRange] = React.useState<Range>('1h');
    const [round, setRound] = React.useState(0);
    const {target} = props;
    return (
        <div className='kargo-ui'>
            <div className='kargo-ui__bar'>
                <Choice label='View' choices={props.views} chosen={view} choose={setView} />
                <span className='kargo-ui__grow' />
                {RANGED.includes(view) && <Choice label='Time range' choices={RANGES} chosen={range} choose={setRange} />}
                <button
                    type='button'
                    className='argo-button argo-button--base-o'
                    onClick={() => {
                        setRound(round + 1);
                    }}>
                    Reload
                </button>
            </div>
            {view === 'Overview' && <TeamSection target={target} round={round} />}
            {view === 'Metrics' && <MetricsSection target={target} range={range} round={round} />}
            {view === 'Logs' && (
                <LinesSection key='logs' target={target} path='logs' range={range} round={round} title='Logs' source='Pod' levels={{warning: 'Warnings and errors', error: 'Errors'}} />
            )}
            {view === 'Events' && <LinesSection key='events' target={target} path='events' range={range} round={round} title='Events' source='Object' levels={{warning: 'Warnings'}} />}
            {view === 'Vulnerabilities' && <VulnerabilitiesSection target={target} round={round} />}
        </div>
    );
}

export function ObserveTab(props: {application: Application}) {
    return <Views target={{application: props.application, resource: null}} views={VIEWS} first='Overview' />;
}

// The same for the pods of one resource. The team and the image are not its own, so they are with the Application.
export function ResourceTab(props: {application: Application; resource: Resource}) {
    const {kind, metadata} = props.resource;
    return <Views key={`${kind}/${metadata.name}`} target={{application: props.application, resource: {kind, name: metadata.name}}} views={RANGED} first='Metrics' />;
}
