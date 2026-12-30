import * as React from 'react';
import {BridgeError, RANGES, Range, getAnswer} from './api';
import {ChartCard} from './chart';
import {asBridgeError} from './overview';
import {AdvisoryLink, ErrorNotice, Loading, Status, Time} from './parts';
import {Application, Line, Lines, Metrics, ScannedImage, Vulnerabilities} from './types';

const GRAFANA = 'https://grafana.lab.localhost/d/team';

interface Answer<T> {
    value: T | null;
    error: BridgeError | null;
}

// Asked when the tab opens, for another range, and on demand. Nothing polls: the numbers are in the stores anyway.
function useAnswer<T>(app: Application, path: string): Answer<T> & {reload: () => void} {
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
        getAnswer<T>({metadata: {name, namespace}, spec: {project}}, path).then(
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
    }, [name, namespace, project, path, attempt]);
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
    const {value, error, reload} = useAnswer<Lines>(props.app, `${props.path}?range=${props.range}`);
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
    const {value, error, reload} = useAnswer<Metrics>(props.app, `metrics?range=${props.range}`);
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

// What Trivy finds in an image today that was clean when CI released it.
function foundText(image: ScannedImage, severity: string): string {
    if (image.scanned === 0) {
        return 'not known yet';
    }
    const all = image.found[severity] ?? 0;
    return all === 0 ? 'none' : `${all}, ${image.found[`${severity}-fixable`] ?? 0} with a fix`;
}

const LISTED = ['CRITICAL', 'HIGH'];

function FindingsTable(props: {found: Vulnerabilities}) {
    const {images, listed} = props.found;
    const total = images.flatMap(image => LISTED.map(severity => image.found[severity] ?? 0)).reduce((sum, count) => sum + count, 0);
    // During a rollout two versions run, and each has its own.
    const several = images.length > 1;
    return (
        <>
            <div className='kargo-ui__lines'>
                <table className='kargo-ui__table' aria-label='Critical and high vulnerabilities'>
                    <thead>
                        <tr>
                            <th scope='col'>Severity</th>
                            <th scope='col'>Vulnerability</th>
                            <th scope='col'>Package</th>
                            <th scope='col'>Installed</th>
                            <th scope='col'>Fixed in</th>
                            <th scope='col'>What it is</th>
                            {several && <th scope='col'>Image</th>}
                        </tr>
                    </thead>
                    <tbody>
                        {listed.map(found => (
                            <tr key={`${found.image} ${found.id} ${found.package} ${found.installed}`}>
                                <td>
                                    <span className={`kargo-ui__severity${found.severity === 'CRITICAL' ? ' kargo-ui__severity--critical' : ''}`}>{found.severity.toLowerCase()}</span>
                                </td>
                                <td className='kargo-ui__nowrap'>
                                    <AdvisoryLink id={found.id} />
                                </td>
                                <td>{found.package}</td>
                                <td className='kargo-ui__text'>{found.installed}</td>
                                {found.fixed === '' ? <td className='kargo-ui__nowrap'>no fix yet</td> : <td className='kargo-ui__text'>{found.fixed}</td>}
                                <td>{found.title}</td>
                                {several && <td>{found.image}</td>}
                            </tr>
                        ))}
                    </tbody>
                </table>
            </div>
            {listed.length < total && (
                <p className='kargo-ui__muted'>
                    These are the {listed.length} most urgent of {total}. The counts above are complete.
                </p>
            )}
        </>
    );
}

function VulnerabilitiesSection(props: {app: Application}) {
    const {value, error, reload} = useAnswer<Vulnerabilities>(props.app, 'vulnerabilities');
    return (
        <section className='kargo-ui__pipeline' aria-label='Vulnerabilities'>
            <h3>Vulnerabilities</h3>
            {error && <ErrorNotice error={error} retry={reload} />}
            {!value && !error && <Loading />}
            {value?.images.length === 0 && <p className='kargo-ui__empty kargo-ui__muted'>The images that run are not scanned yet.</p>}
            {value && value.images.length > 0 && (
                <table className='kargo-ui__table'>
                    <thead>
                        <tr>
                            <th scope='col'>Image that runs</th>
                            <th scope='col'>Critical</th>
                            <th scope='col'>High</th>
                            <th scope='col'>Scanned</th>
                        </tr>
                    </thead>
                    <tbody>
                        {value.images.map(image => (
                            <tr key={image.image}>
                                <th scope='row'>{image.image}</th>
                                <td>
                                    <Status tone={image.found['CRITICAL-fixable'] ? 'bad' : 'idle'} text={foundText(image, 'CRITICAL')} />
                                </td>
                                <td>{foundText(image, 'HIGH')}</td>
                                <td>{image.scanned === 0 ? 'not yet: a new image takes some minutes' : <Time time={new Date(image.scanned * 1000).toISOString()} />}</td>
                            </tr>
                        ))}
                    </tbody>
                </table>
            )}
            {value && value.listed.length > 0 && <FindingsTable found={value} />}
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
            <VulnerabilitiesSection key={round} app={application} />
        </div>
    );
}
