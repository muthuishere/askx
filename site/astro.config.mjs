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
			title: 'Askx',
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
					projectName: 'Askx',
					description:
						'Askx (MIT) is a Go CLI and library built on ToolNexus: one call in, one result out, inside a token or USD budget, an approval policy and an always-on audit log. Profiles in one askx.yaml name the provider, key variable and model for text, image, video and decision calls; agents are markdown files called as askx @name; askx serve answers over HTTP and MCP.',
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
						{ label: 'Askx and similar tools', slug: 'compare' },
						{ label: 'Askx and other agents', slug: 'compare-agents' },
					],
				},
				{
					label: 'Calls',
					items: [
						{ label: 'Attachments', slug: 'attachments' },
						{ label: 'Structured output', slug: 'structured-output' },
						{ label: 'Sessions', slug: 'sessions' },
						{ label: 'Output and streaming', slug: 'output' },
					],
				},
				{
					label: 'Images and video',
					items: [
						{ label: 'Make an image', slug: 'image' },
						{ label: 'Make a video', slug: 'video' },
						{ label: 'Cost, approval and files', slug: 'media' },
					],
				},
				{
					label: 'Decisions',
					items: [
						{ label: 'Decide', slug: 'decide' },
						{ label: 'Pick, rank and filter', slug: 'decide-lists' },
						{ label: 'Images, audio, video, PDF', slug: 'decide-media' },
						{ label: 'Decision profiles', slug: 'decide-profiles' },
					],
				},
				{
					label: 'Agents',
					items: [
						{ label: 'Write and call an agent', slug: 'agents' },
						{ label: 'Ask several models', slug: 'council' },
						{ label: 'Agents in a repository', slug: 'agents-project' },
						{ label: 'Agents in other tools', slug: 'agents-export' },
					],
				},
				{
					label: 'Composition and automation',
					items: [
						{ label: 'Composition', slug: 'composition' },
						{ label: 'Automation and scripting', slug: 'automation' },
						{ label: 'Scheduled agents', slug: 'scheduled-agents' },
						{ label: 'Server and MCP', slug: 'serve' },
						{ label: 'Go library', slug: 'library' },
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
