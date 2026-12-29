import {defineConfig} from '@playwright/test';

export default defineConfig({
    testDir: 'tests',
    // The Chrome of the machine: laptops and GitHub's runners have one.
    use: {channel: 'chrome', trace: 'off', screenshot: 'off', video: 'off'},
    forbidOnly: true,
    reporter: 'list'
});
