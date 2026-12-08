# Is a project ready?

Agent workflows deliver well on some projects and struggle on others. Before
handing a project's intents to ordos workflows, check the criteria below with
the project team. Each has three possible answers: in place, to complete, or a
blocker that needs a decision.

## Readiness criteria

| Criterion | Question | In place | To complete | Blocker |
|---|---|---|---|---|
| Steady work | Does the project have intents to hand over, regularly and in sufficient number? | Intents arrive regularly. | Few intents, or only in waves: build a reserve with the team. | The application no longer changes. |
| Tests that run alone | Do the tests rerun on their own, without touching production systems, and say whether a change is correct? | A suite passes today and reruns without intervention. External dependencies are simulated and test data is available. | Tests are incomplete, unstable, manual, or run only against real systems: build the simulations and data sets. | The only way to check a change is in production. |
| Self-contained environment | Can an agent fetch the code, build it, run it and change it on its own? | The application builds and starts in a container with its dependencies. | Containerize it or script its startup. | The code cannot be changed, or the application runs only in its target environment. |
| Team practice | Does the team already work with well-described intents, code review, continuous integration and current documentation? | Intents have acceptance criteria, every change is reviewed and built, documentation is current. | Some of this is missing: support the team and complete the documentation with the people who know the domain. | Rarely a blocker on its own. |
| External dependencies | Does delivery depend on other teams or systems, especially their test environments? | Dependencies have stable test environments or are simulated. | Environments are missing, shared or unstable, or another team must open access: agree contacts and lead times. | An essential system with no test environment that cannot be simulated. |

When every criterion is in place, start. When some are to complete, the list
becomes the preparation plan. A blocker needs a decision before going further.

## Preparing a project

- **A first batch of intents.** Written, ready intents to try the workflows
  on and adjust them. They show what the workflows deliver well on this
  project.
- **Data use approved.** Agents work on copies of data in test environments.
  Classify the data in scope and get its use approved before the first
  intent. See [Threat model for agent jobs](security.md#threat-model-for-agent-jobs).
- **A job image.** An image with the agent CLI, the build tools and what the
  application needs to start, so each job can build and run it. Declare
  [compute](formats.md#compute) limits that fit.
- **A clear human process.** Who describes the need, who approves it, who
  reviews, who delivers, and in what order. Workflows take over this path and
  keep its approvals. Map it to tracker states. See
  [From idea to delivery](delivery-flow.md).
- **An `AGENTS.md` in each repository.** Conventions, architecture, build and
  test commands. See [Writing agent instructions](agent-instructions.md).
- **Usable documentation.** It need not be complete; gaps are filled with the
  people who know the domain, intent by intent. Publish it as
  [knowledge](knowledge-and-memory.md) so agents can search it.
- **A baseline.** Measure a few indicators before the first intent, chosen
  with the team: lead time, defects, time spent. Measure them again after the
  first batches, with the share of intents handed to workflows.
  [Usage and statistics](reporting.md) give cost and run figures per element.
- **A team that can keep pace.** Workflows move at the speed of people's
  answers, approvals and reviews. Plan their time for it.

## Roles day to day

The tracker and the forge stay the team's tools. What changes is where each
person spends time.

| Role | Hands over | Keeps | Watch |
|---|---|---|---|
| Product owner | Formatting intents and the back-and-forth to clarify them | Priorities, business decisions, the go-ahead to develop, acceptance on proof | The quality of the first request shapes everything after it. Reviewing a refined intent still takes time. |
| Technical lead | First-pass review and checking tests by hand | Technical decisions, the rules agents follow, the merge | Review work concentrates on the leads: spread it. Document the rules agents need and verify that their changes follow them. |
| Developer | Small repetitive fixes and setting up test environments | Complex work, design, peer review; their own agent for exploration | Choosing which intents go to workflows. Understanding generated code well enough to maintain it. Taking over a branch when a workflow stops. |
| Tester | Running scenarios by hand, collecting screenshots and reports | Test design, the scenario suite and its conventions, the qualification decision | Each scenario must set up and clean up its own data. [Proof](proof.md) shows what was checked and its limits; it does not replace qualification. |
| Operator | Nothing | The ordos server, its secrets, runtime and network policies | See the [production checklist](production.md). |

Each person can follow an intent on its element page in ordos: its tracking
entries, including those awaiting a person, its runs, statistics, files and
memories. See [Elements](interface.md#elements) in the interface guide.
