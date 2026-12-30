import * as React from 'react';
import {Chart, Metrics, Point, Series} from './types';

const WIDTH = 480;
const HEIGHT = 130;
const TICKS = 2;

const decimal = new Intl.NumberFormat('en', {maximumSignificantDigits: 3});

export function valueText(unit: string, value: number): string {
    switch (unit) {
        case 'bytes':
            return value < 2 ** 30 ? `${decimal.format(value / 2 ** 20)} MiB` : `${decimal.format(value / 2 ** 30)} GiB`;
        case 'bytes per second':
            return value < 1000 ? `${decimal.format(value)} B/s` : value < 1e6 ? `${decimal.format(value / 1000)} kB/s` : `${decimal.format(value / 1e6)} MB/s`;
        case 'percent':
            return `${decimal.format(value)} %`;
        case 'seconds':
            return value < 1 ? `${decimal.format(value * 1000)} ms` : `${decimal.format(value)} s`;
        case 'EUR per month':
            return `€${value.toFixed(2)}`;
        case 'per second':
            return `${decimal.format(value)}/s`;
        default:
            return decimal.format(value);
    }
}

// The next of 1, 2, 5, 10, 20 … that every value fits under, in MiB or GiB for bytes.
function ceiling(unit: string, highest: number): number {
    const scale = unit !== 'bytes' ? 1 : highest < 2 ** 30 ? 2 ** 20 : 2 ** 30;
    if (highest <= 0) {
        return scale;
    }
    const power = 10 ** Math.floor(Math.log10(highest / scale));
    const step = [1, 2, 5].find(factor => factor * power * scale >= highest) ?? 10;
    return step * power * scale;
}

// A status keeps its colour, whichever others there are. What a pod asked for is a line to compare with, not data.
const TONES: Partial<Record<string, string>> = {'2xx': '1', '3xx': '3', '4xx': '4', '5xx': 'bad', requested: 'limit', limit: 'limit', '50 %': '1', '95 %': '2', '99 %': '3', cpu: '1', memory: '2', storage: '3'};

// A pod has one colour in all charts: that of its place in the list.
function toneOf(chart: Chart, pods: string[], series: Series): string {
    const place = chart.perPod ? pods.indexOf(series.name) : -1;
    return `kargo-ui__series--${place >= 0 ? place + 1 : (TONES[series.name] ?? '1')}`;
}

// A time without a value is a gap in the line. A point between two gaps is a dot.
function pathOf(points: Point[], step: number, x: (time: number) => number, y: (value: number) => number): string {
    return points
        .map((point, index) => {
            const before = points[index - 1];
            const at = `${x(point.time).toFixed(1)} ${y(point.value).toFixed(1)}`;
            return before && point.time - before.time <= step ? `L${at}` : `M${at}L${at}`;
        })
        .join('');
}

function highestOf(points: Point[]): number {
    return points.reduce((highest, point) => Math.max(highest, point.value), 0);
}

function timeText(time: number, range: number): string {
    const options: Intl.DateTimeFormatOptions = range > 86400 ? {weekday: 'short', hour: '2-digit', minute: '2-digit'} : {hour: '2-digit', minute: '2-digit'};
    return new Date(time * 1000).toLocaleString(undefined, options);
}

export function ChartCard(props: {chart: Chart; metrics: Metrics}) {
    const {chart} = props;
    const {start, end, step, pods} = props.metrics;
    const [shown, setShown] = React.useState<number | null>(null);
    const top = ceiling(chart.unit, Math.max(0, ...chart.series.map(series => highestOf(series.points))));
    const x = (time: number) => ((time - start) / (end - start)) * WIDTH;
    const y = (value: number) => HEIGHT - (value / top) * HEIGHT;
    const show = (time: number) => {
        setShown(Math.min(end, Math.max(start, start + Math.round((time - start) / step) * step)));
    };
    const follow = (event: React.PointerEvent<SVGSVGElement>) => {
        const box = event.currentTarget.getBoundingClientRect();
        show(start + ((event.clientX - box.left) / box.width) * (end - start));
    };
    const move = (event: React.KeyboardEvent) => {
        const direction = event.key === 'ArrowLeft' ? -1 : event.key === 'ArrowRight' ? 1 : 0;
        if (direction !== 0) {
            event.preventDefault();
            show((shown ?? end) + direction * step);
        }
    };
    const hide = () => {
        setShown(null);
    };
    const at = (series: Series, time: number) => series.points.find(point => point.time === time);
    const text = (point: Point | undefined) => (point ? valueText(chart.unit, point.value) : 'none');
    const heading = `kargo-ui-chart-${chart.id}`;
    return (
        <section className='kargo-ui__chart' aria-labelledby={heading}>
            <h4 id={heading}>{chart.title}</h4>
            {chart.series.length === 0 ? (
                <p className='kargo-ui__empty kargo-ui__muted'>Nothing measured in this time.</p>
            ) : (
                <>
                    <div className='kargo-ui__plot'>
                        <div className='kargo-ui__axis' aria-hidden='true'>
                            {Array.from({length: TICKS + 1}, (_, index) => (
                                <span key={index}>{valueText(chart.unit, top * (1 - index / TICKS))}</span>
                            ))}
                        </div>
                        <div className='kargo-ui__canvas'>
                            <svg
                                viewBox={`0 0 ${WIDTH} ${HEIGHT}`}
                                preserveAspectRatio='none'
                                role='img'
                                aria-label={`${chart.title}. The arrow keys read the values.`}
                                tabIndex={0}
                                onPointerMove={follow}
                                onPointerLeave={hide}
                                onBlur={hide}
                                onKeyDown={move}>
                                {Array.from({length: TICKS + 1}, (_, index) => (
                                    <line key={index} className='kargo-ui__grid' x1={0} x2={WIDTH} y1={(index / TICKS) * HEIGHT} y2={(index / TICKS) * HEIGHT} />
                                ))}
                                {shown !== null && <line className='kargo-ui__crosshair' x1={x(shown)} x2={x(shown)} y1={0} y2={HEIGHT} />}
                                {chart.series.map(series => (
                                    <path key={series.name} className={`kargo-ui__line ${toneOf(chart, pods, series)}`} d={pathOf(series.points, step, x, y)} />
                                ))}
                            </svg>
                            {shown !== null && (
                                <div className={`kargo-ui__tooltip${x(shown) > WIDTH / 2 ? ' kargo-ui__tooltip--left' : ''}`} style={{left: `${(x(shown) / WIDTH) * 100}%`}} role='status'>
                                    <div className='kargo-ui__muted'>{timeText(shown, end - start)}</div>
                                    {chart.series.map(series => (
                                        <div key={series.name}>
                                            <i aria-hidden='true' className={`kargo-ui__key ${toneOf(chart, pods, series)}`} />
                                            <strong>{text(at(series, shown))}</strong> {series.name}
                                        </div>
                                    ))}
                                </div>
                            )}
                            <div className='kargo-ui__times' aria-hidden='true'>
                                <span>{timeText(start, end - start)}</span>
                                <span>{timeText(end, end - start)}</span>
                            </div>
                        </div>
                    </div>
                    <table className='kargo-ui__legend'>
                        <thead>
                            <tr>
                                <th scope='col'>{chart.unit === 'count' ? 'Count' : chart.unit}</th>
                                <th scope='col'>Now</th>
                                <th scope='col'>Highest</th>
                            </tr>
                        </thead>
                        <tbody>
                            {chart.series.map(series => (
                                <tr key={series.name}>
                                    <th scope='row'>
                                        <i aria-hidden='true' className={`kargo-ui__key ${toneOf(chart, pods, series)}`} />
                                        {series.name}
                                    </th>
                                    <td>{text(at(series, end))}</td>
                                    <td>{valueText(chart.unit, highestOf(series.points))}</td>
                                </tr>
                            ))}
                        </tbody>
                    </table>
                </>
            )}
        </section>
    );
}
