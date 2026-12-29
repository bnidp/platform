import {defineConfig} from 'eslint/config';
import tseslint from 'typescript-eslint';

export default defineConfig(
    {ignores: ['dist', '**/*.cjs']},
    tseslint.configs.strictTypeChecked,
    {
        languageOptions: {parserOptions: {projectService: {allowDefaultProject: ['eslint.config.js']}}},
        rules: {'@typescript-eslint/restrict-template-expressions': ['error', {allowNumber: true}]}
    }
);
