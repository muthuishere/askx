# Where evals came from

Background for [evals.md](evals.md). Read on 2026-12-30: the linked pages, and for papers the abstract only. The dates for OpenAI Evals and promptfoo come from search results.

No one person invented evals. The idea, fixed questions with known answers and a score, is older than language models. What changed is who writes the questions and who marks the answers.

| When | Who | What they did | What it teaches us |
|---|---|---|---|
| 1960s | Cyril Cleverdon, College of Aeronautics, Cranfield | [Tested ways of indexing papers](https://en.wikipedia.org/wiki/Cranfield_experiments) with a set of documents and questions. One method went from worst to best after a small change in how its cards were laid out | Small details can move a score more than the idea under test |
| 2002 | Papineni, Roukos, Ward, Zhu | [BLEU](https://aclanthology.org/P02-1040/): a program scores machine translation | A check that runs by itself gets run often |
| 2022 | The HELM authors | [30 models on the same scenarios](https://arxiv.org/abs/2211.09110), 7 measures, not accuracy alone | Same conditions for both sides, or the comparison means little |
| March 2023 | OpenAI | [OpenAI Evals](https://github.com/openai/evals), a framework and a shared collection, released with GPT-4 | "Evals" became an everyday word for builders (my reading, not a sourced claim) |
| 2023 | Ian Webster | [promptfoo](https://www.promptfoo.dev/docs/intro/), by someone who [led LLM engineering at Discord](https://www.promptfoo.dev/about/): test cases in a plain file | Cases without code |
| June 2023 | Lianmin Zheng and others | [A model as judge](https://arxiv.org/abs/2306.05685). Strong judges agreed with people over 80% of the time, but favoured position, length and their own kind of answer | Useful, and it needs checking |
| Spring 2024 | UK AI Safety Institute, now AI Security Institute; [JJ Allaire](https://www.aisi.gov.uk/blog/releasing-aisis-engineering-playbook) is named as its creator | [Inspect](https://www.aisi.gov.uk/blog/open-sourcing-our-testing-framework-inspect): dataset, solver, scorer | Keep the answering and the scoring apart |
| April 2024 | Shreya Shankar and others | [Who validates the validators?](https://arxiv.org/abs/2404.12272) People need criteria to grade answers, but grading is how they find their criteria | Let people start by marking real answers |
| June 2024 | Shunyu Yao and others | [tau-bench](https://arxiv.org/abs/2406.12045): does an agent succeed every time, not once? The agents tested were quite inconsistent | Repeat each case |
| Nov 2024 | Evan Miller | [Error bars for evals](https://arxiv.org/abs/2411.00640): an eval is an experiment, so treat its noise as one | Do not report a difference that chance explains |

[Anthropic's guide to agent evals](https://www.anthropic.com/engineering/demystifying-evals-for-ai-agents) (January 2026) separates two kinds: "what can it do?", which starts low, and "does it still do what it did?", which should stay near 100%. Askx would start with the second.
