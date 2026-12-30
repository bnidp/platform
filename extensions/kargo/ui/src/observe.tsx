import * as React from 'react';
import {BridgeError, RANGES, Range, getAnswer} from './api';
import {ChartCard} from './chart';
import {asBridgeError} from './overview';
import {ErrorNotice, Loading} from './parts';
import {Application, Line, Lines, Metrics} from './types';

const GRAFANA = 'https://grafana.lab.localhost/d/team';

interface Answer<T> {
    value: T | null;
    error: BridgeError | null;
}

// Asked when the tab opens, for another range, and on demand. Nothing polls: the numbers are in the stores anyway.
function useAnswer<T>(app: Application, path: string, range: Range): Answer<T> & {reload: () => void} {
    const [answer, setAnswer] = React.useState<Answer<T>>({value: null, error: null});
    const [attempt, setAttempt] = React.useState(0);
    const {name, namespace} = app.metadata;
    const {project} = app.spec;
    React.useEffect(() => {
        let wanted = true;
        const show = (result: Answer<T>) => {
            if (wanted) {
                setAnswer(result);
            }
        };
        getAnswer<T>({metadata: {name, namespace}, spec: {project}}, path, range).then(
            value => {
                show({value, error: null});
            },
            (error: unknown) => {
                show({value: null, error: asBridgeError(error)});
            }
        );
        return () => {
            wanted = false;
        };
    }, [name, namespace, project, path, range, attempt]);
    return {
        ...answer,
        reload: () => {
            setAttempt(attempt + 1);
        }
    };
}

function matches(line: Line, words: string): boolean {
    const fields = Object.entries(line.fields).map(([name, value]) => `${name}=${value}`);
    return [line.source, line.level, line.message, ...fields].join(' ').toLowerCase().includes(words.toLowerCase());
}

const CLOCK: Intl.DateTimeFormatOptions = {month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit'};
const LOUD = ['warning', 'warn', 'error', 'fatal', 'critical'];

function LineRow(props: {line: Line}) {
    const {line} = props;
    const loud = LOUD.includes(line.level.toLowerCase());
    return (
        <tr>
            <td>
                <time dateTime={line.time}>{new Date(line.time).toLocaleString(undefined, CLOCK)}</time>
            </td>
            <td>
                {loud && <i aria-hidden='true' className='fa fa-exclamation-triangle kargo-ui__tone--bad' />} {line.level}
            </td>
            <td className='kargo-ui__text'>
                {line.message}
                {Object.entries(line.fields).map(([name, value]) => (
                    <span key={name} className='kargo-ui__field'>
                        {name}={value}
                    </span>
                ))}
            </td>
            <td className='kargo-ui__text kargo-ui__muted'>{line.source}</td>
        </tr>
    );
}

function LinesSection(props: {app: Application; path: string; range: Range; title: string; source: string}) {
    const {value, error, reload} = useAnswer<Lines>(props.app, props.path, props.range);
    const [words, setWords] = React.useState('');
    const found = value?.lines.filter(line => matches(line, words)) ?? [];
    return (
        <section className='kargo-ui__pipeline' aria-label={props.title}>
            <div className='kargo-ui__bar'>
                <h3 className='kargo-ui__grow'>{props.title}</h3>
                {value && value.lines.length > 0 && (
                    <input
                        type='search'
                        className='argo-field'
                        aria-label={`Filter ${props.title}`}
                        placeholder='Filter these lines'
                        value={words}
                        onChange={event => {
                            setWords(event.target.value);
                        }}
                    />
                )}
            </div>
            {error && <ErrorNotice error={error} retry={reload} />}
            {!value && !error && <Loading />}
            {value && found.length === 0 && <p className='kargo-ui__empty kargo-ui__muted'>{value.lines.length === 0 ? 'Nothing in this time.' : 'No line has this text.'}</p>}
            {value && found.length > 0 && (
                <div className='kargo-ui__lines'>
                    <table className='kargo-ui__table'>
                        <thead>
                            <tr>
                                <th scope='col'>Time</th>
                                <th scope='col'>Level</th>
                                <th scope='col'>Message</th>
                                <th scope='col'>{props.source}</th>
                            </tr>
                        </thead>
                        <tbody>
                            {found.map((line, index) => (
                                <LineRow key={index} line={line} />
                            ))}
                        </tbody>
                    </table>
                </div>
            )}
            {value && value.lines.length >= value.limit && <p className='kargo-ui__muted'>These are the newest {value.limit}. Grafana has the others.</p>}
        </section>
    );
}

function MetricsSection(props: {app: Application; range: Range}) {
    const {value, error, reload} = useAnswer<Metrics>(props.app, 'metrics', props.range);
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

export function ObserveTab(props: {application: Application}) {
    const [range, setRange] = React.useState<Range>('1h');
    const [round, setRound] = React.useState(0);
    const {application} = props;
    return (
        <div className='kargo-ui'>
            <div className='kargo-ui__bar' role='group' aria-label='Time range'>
                {RANGES.map(choice => (
                    <button
                        key={choice}
                        type='button'
                        aria-pressed={choice === range}
                        className={`argo-button argo-button--base${choice === range ? '' : '-o'}`}
                        onClick={() => {
                            setRange(choice);
                        }}>
                        {choice}
                    </button>
                ))}
                <button
                    type='button'
                    className='argo-button argo-button--base-o'
                    onClick={() => {
                        setRound(round + 1);
                    }}>
                    Reload
                </button>
            </div>
            {/* The key drops what was shown for another range, so that nobody reads old numbers under a new one. */}
            <React.Fragment key={`${range} ${round}`}>
                <MetricsSection app={application} range={range} />
                <LinesSection app={application} path='logs' range={range} title='Logs' source='Pod' />
                <LinesSection app={application} path='events' range={range} title='Events' source='Object' />
            </React.Fragment>
        </div>
    );
}
