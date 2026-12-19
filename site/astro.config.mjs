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
				'Go CLI and library for calling models: one call in, one result out, inside a budget, a policy and an audit trail. A call can be direct, run an agent defined in a markdown file, decide yes, no or unsure, or write an image or a video.',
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
						'askx (MIT) is a Go CLI and library built on ToolNexus: one call in, one result out, inside a token or USD budget, an approval policy and an always-on audit log. Profiles in one askx.yaml name the provider, key variable and model for text, image, video and decision calls; agents are markdown files called as askx @name; askx serve answers over HTTP and MCP.',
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
						{ label: 'Profiles and providers', slug: 'profiles' },
					],
				},
				{
					label: 'Calls',
					items: [
						{ label: 'Agents', slug: 'agents' },
						{ label: 'Decide', slug: 'decide' },
						{ label: 'Structured output', slug: 'structured-output' },
						{ label: 'Attachments', slug: 'attachments' },
						{ label: 'Images and video', slug: 'media' },
						{ label: 'Sessions', slug: 'sessions' },
					],
				},
				{
					label: 'Safety',
					items: [
						{ label: 'Tools and MCP', slug: 'tools' },
						{ label: 'Policy and approval', slug: 'policy' },
						{ label: 'Budget and cost', slug: 'budget' },
						{ label: 'Audit', slug: 'audit' },
					],
				},
				{
					label: 'Working with askx',
					items: [
						{ label: 'Composition', slug: 'composition' },
						{ label: 'Output and streaming', slug: 'output' },
						{ label: 'Automation and scripting', slug: 'automation' },
						{ label: 'Server and MCP', slug: 'serve' },
						{ label: 'Go library', slug: 'library' },
					],
				},
				{
					label: 'Reference',
					items: [
						{ label: 'CLI and exit codes', slug: 'reference' },
						{ label: 'Limitations', slug: 'limitations' },
					],
				},
			],
		}),
	],
});
