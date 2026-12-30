import * as React from 'react';
import {Range} from './api';
import {ErrorNotice, Loading} from './parts';
import {Line, Lines} from './types';
import {Target, useAnswer} from './use-answer';

const CLOCK: Intl.DateTimeFormatOptions = {month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit'};
const LOUD = ['warning', 'warn', 'error', 'fatal', 'critical'];
// The bridge takes no more.
const MAX_SEARCH = 200;

// The one field that leads somewhere, and only when it looks as OpenTelemetry writes it: a program can print anything.
const TRACE_ID = /^[0-9a-f]{32}$/;

function traceUrl(id: string): string {
    const panes = {a: {datasource: 'traces', queries: [{refId: 'A', datasource: {uid: 'traces'}, query: id}], range: {from: 'now-7d', to: 'now'}}};
    return `https://grafana.lab.localhost/explore?${new URLSearchParams({schemaVersion: '1', panes: JSON.stringify(panes)}).toString()}`;
}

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
                        {name}=
                        {name === 'trace_id' && TRACE_ID.test(value) ? (
                            <a href={traceUrl(value)} target='_blank' rel='noopener noreferrer'>
                                {value}
                            </a>
                        ) : (
                            value
                        )}
                    </span>
                ))}
            </td>
            <td className='kargo-ui__text kargo-ui__muted'>{line.source}</td>
        </tr>
    );
}

interface Search {
    text: string;
    level: string;
}

function SearchForm(props: {title: string; levels: Record<string, string>; search: (search: Search) => void}) {
    const [text, setText] = React.useState('');
    const [level, setLevel] = React.useState('');
    return (
        <form
            className='kargo-ui__bar'
            role='search'
            aria-label={`Search ${props.title}`}
            onSubmit={event => {
                event.preventDefault();
                props.search({text: text.trim(), level});
            }}>
            <input
                type='search'
                className='argo-field'
                aria-label='Text'
                placeholder='Text anywhere in a line'
                maxLength={MAX_SEARCH}
                value={text}
                onChange={event => {
                    setText(event.target.value);
                }}
            />
            <select
                className='argo-field'
                aria-label='Level'
                value={level}
                onChange={event => {
                    setLevel(event.target.value);
                    props.search({text: text.trim(), level: event.target.value});
                }}>
                <option value=''>All levels</option>
                {Object.entries(props.levels).map(([value, label]) => (
                    <option key={value} value={value}>
                        {label}
                    </option>
                ))}
            </select>
            <button type='submit' className='argo-button argo-button--base-o'>
                Search
            </button>
        </form>
    );
}

// The stores search all lines of the time range, not only those that are shown.
export function LinesSection(props: {target: Target; path: string; range: Range; round: number; title: string; source: string; levels: Record<string, string>}) {
    const [search, setSearch] = React.useState<Search>({text: '', level: ''});
    const {value, error, reload} = useAnswer<Lines>(props.target, props.path, {range: props.range, ...search}, props.round);
    const searched = search.text !== '' || search.level !== '';
    return (
        <section className='kargo-ui__pipeline' aria-label={props.title}>
            <div className='kargo-ui__bar'>
                <h3 className='kargo-ui__grow'>{props.title}</h3>
                <SearchForm title={props.title} levels={props.levels} search={setSearch} />
            </div>
            {error && <ErrorNotice error={error} retry={reload} />}
            {!value && !error && <Loading />}
            {value?.lines.length === 0 && <p className='kargo-ui__empty kargo-ui__muted'>{searched ? 'Nothing in this time matches the search.' : 'Nothing in this time.'}</p>}
            {value && value.lines.length > 0 && (
                <div className='kargo-ui__lines' tabIndex={0} role='region' aria-label={`Lines of ${props.title}`}>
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
                            {value.lines.map((line, index) => (
                                <LineRow key={index} line={line} />
                            ))}
                        </tbody>
                    </table>
                </div>
            )}
            {value && value.lines.length >= value.limit && (
                <p className='kargo-ui__muted'>These are the newest {value.limit}. Search for a text or a level to find older ones.</p>
            )}
        </section>
    );
}
