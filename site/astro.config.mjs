// @ts-check
import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';
import starlightLlmsTxt from 'starlight-llms-txt';

const site = process.env.SITE ?? 'https://muthuishere.github.io';
const base = process.env.BASE ?? '/askx';

export default defineConfig({
	site,
	base,
	output: 'static',
	trailingSlash: 'always',
	integrations: [
		starlight({
			title: 'askx',
			description:
				'Headless coding-agent CLI and Go library: choose the model or agent per call (OpenAI-compatible and Anthropic APIs, Devin, ACP agents, Codex, Claude, OpenCode and other CLIs) and the tool harness (standard, Freehand, CodeMode).',
			head: [
				{
					tag: 'script',
					content:
						"try{if(localStorage.getItem('starlight-theme')===null)localStorage.setItem('starlight-theme','light')}catch(e){}",
				},
			],
			expressiveCode: {
				defaultProps: { wrap: true },
			},
			plugins: [
				starlightLlmsTxt({
					projectName: 'askx',
					description:
						'AskX (MIT): a headless coding-agent CLI and Go library on ToolNexus. One profiles.yaml for OpenAI-compatible and Anthropic APIs, native Devin, ACP agents and agent CLIs; per-call harness modes (toolnexus, freehand, codemode, raw, native); portable sessions; image/PDF attachments; JSON Schema output; fallbacks, budgets, policy and audit. Token usage and cost in --full output for API profiles.',
				}),
			],
			customCss: [
				'@fontsource/gfs-didot',
				'@fontsource-variable/source-sans-3',
				'@fontsource-variable/jetbrains-mono',
				'./src/styles/askx.css',
			],
			social: [
				{ icon: 'github', label: 'GitHub', href: 'https://github.com/muthuishere/askx' },
			],
			editLink: {
				baseUrl: 'https://github.com/muthuishere/askx/edit/main/site/',
			},
			sidebar: [
				{
					label: 'Start',
					items: [
						{ label: 'Quick start', slug: 'quickstart' },
						{ label: 'Models and profiles', slug: 'profiles' },
					],
				},
				{
					label: 'Core',
					items: [
						{ label: 'Harness modes', slug: 'harness' },
						{ label: 'Sessions', slug: 'sessions' },
						{ label: 'Attachments', slug: 'attachments' },
						{ label: 'Output, tokens and cost', slug: 'output' },
						{ label: 'Tools, MCP and policy', slug: 'tools' },
						{ label: 'Go library', slug: 'library' },
						{ label: 'JevX judgements', slug: 'jevx' },
						{ label: 'Reusable subagent skills', slug: 'subagents' },
					],
				},
				{
					label: 'Reference',
					items: [
						{ label: 'CLI & exit codes', slug: 'reference' },
						{ label: 'Limitations', slug: 'limitations' },
					],
				},
			],
		}),
	],
});
