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
				'One CLI and Go library for OpenAI, Anthropic, Ollama, ACP agents (Devin, OpenCode), and coding CLIs (Claude, Copilot, Gemini) — with host-owned tools, MCP, skills, JSON Schema validation, reusable subagent skills, budgets, and policy guardrails.',
			head: [
				{
					tag: 'script',
					content:
						"try{if(localStorage.getItem('starlight-theme')===null)localStorage.setItem('starlight-theme','light')}catch(e){}",
				},
			],
			plugins: [
				starlightLlmsTxt({
					projectName: 'askx',
					description:
						'One static Go binary and importable Go library across HTTP LLM APIs, ACP agents, and local coding CLIs — keeping tools, MCP servers, skills, JSON Schema validation, fallback chains, budgets, and policy guardrails on the host.',
				}),
			],
			customCss: [
				'@fontsource-variable/inter',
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
					label: 'Start here',
					items: [
						{ label: 'Quick start', slug: 'quickstart' },
						{ label: 'profiles.yaml', slug: 'profiles' },
					],
				},
				{
					label: 'Core features',
					items: [
						{ label: 'Reusable subagent skills', slug: 'subagents' },
						{ label: 'Go library', slug: 'library' },
					],
				},
				{
					label: 'Reference',
					items: [
						{ label: 'CLI & exit codes', slug: 'reference' },
						{ label: 'Compare', slug: 'compare' },
					],
				},
			],
		}),
	],
});
