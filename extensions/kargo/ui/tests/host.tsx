// The smallest stand-in for Argo CD's page: its React, its extensionsAPI and its theme class.
import * as React from 'react';
import {createRoot} from 'react-dom/client';

type Component = React.ComponentType<{application: object; openFlyout: () => void}>;

const application = {metadata: {name: 'shop-staging', namespace: 'argocd-system'}, spec: {project: 'team-a'}};
const root = document.createElement('div');
root.className = 'theme-light';
document.body.appendChild(root);
const mounted: {view: string; node: React.ReactNode}[] = [];
const mount = (Extension: Component, view: string) => {
    mounted.push({view, node: <Extension key={mounted.length} application={application} openFlyout={() => undefined} />});
};

Object.assign(window, {
    React,
    extensionsAPI: {
        registerAppViewExtension: mount,
        registerStatusPanelExtension: (Extension: Component) => {
            mount(Extension, 'Pipeline');
        },
        registerSystemLevelExtension: () => undefined
    },
    showExtensions: (view: string) => {
        createRoot(root).render(mounted.filter(extension => extension.view === view).map(extension => extension.node));
    }
});
