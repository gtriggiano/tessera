import type { DefaultTheme } from 'vitepress'

// Top navigation and per-section sidebars for the three sections: Guide
// (/guide/), Architecture (/architecture/) and Reference (/reference/). A
// guide's sidebar entry is the title of its page. Every entry must be a page
// that exists: llms.ts builds llms.txt from the sidebar and fails on an entry
// without a page. A page listed in two groups, such as the configuration
// examples, appears once in llms.txt.

export const nav: DefaultTheme.NavItem[] = [
  { text: 'Guide', link: '/guide/what-is-tessera', activeMatch: '^/guide/' },
  { text: 'Architecture', link: '/architecture/', activeMatch: '^/architecture/' },
  { text: 'Reference', link: '/reference/configuration', activeMatch: '^/reference/' },
]

export const sidebar: DefaultTheme.SidebarMulti = {
  '/guide/': [
    {
      text: 'Get started',
      items: [
        { text: 'What is tessera?', link: '/guide/what-is-tessera' },
        { text: 'Quickstart', link: '/guide/quickstart' },
        { text: 'Installation', link: '/guide/installation' },
        { text: 'Configuration examples', link: '/reference/examples' },
        { text: 'Configure tessera with an AI agent', link: '/guide/ai-agents' },
      ],
    },
    {
      text: 'Understand',
      items: [{ text: 'How tessera works', link: '/guide/how-tessera-works' }],
    },
    {
      text: 'Deploy',
      items: [
        { text: 'Connect Envoy', link: '/guide/connect-envoy' },
        { text: 'Set the client address', link: '/guide/client-address' },
        { text: 'Deploy and shut down', link: '/guide/deployment' },
        { text: 'Deploy on Kubernetes', link: '/guide/kubernetes' },
        { text: 'Use tessera with Istio', link: '/guide/istio' },
        { text: 'Use tessera with Envoy Gateway', link: '/guide/envoy-gateway' },
        { text: 'Use tessera with Contour', link: '/guide/contour' },
      ],
    },
    {
      text: 'Write the policy',
      items: [
        { text: 'Write policy rules', link: '/guide/policy-rules' },
        { text: 'Use sets', link: '/guide/sets' },
        { text: 'Enrich requests', link: '/guide/enrichments' },
        { text: 'Shape responses and logs', link: '/guide/responses-and-logs' },
      ],
    },
    {
      text: 'Operate',
      items: [
        { text: 'Monitor with Prometheus', link: '/guide/monitoring' },
        { text: 'Count decisions with custom metrics', link: '/guide/custom-metrics' },
        { text: 'Troubleshooting', link: '/guide/troubleshooting' },
      ],
    },
  ],
  '/architecture/': [
    {
      text: 'Overview',
      items: [{ text: 'Architecture overview', link: '/architecture/' }],
    },
    {
      text: 'How it works',
      items: [
        { text: 'Request flow', link: '/architecture/request-flow' },
        { text: 'Rule evaluation', link: '/architecture/rule-evaluation' },
        { text: 'Sets, databases and refresh', link: '/architecture/sets-and-refresh' },
        { text: 'Startup, readiness and shutdown', link: '/architecture/lifecycle' },
      ],
    },
    {
      text: 'Failures and security',
      items: [
        { text: 'Failure behavior', link: '/architecture/failure-behavior' },
        { text: 'Security model', link: '/architecture/security' },
      ],
    },
  ],
  '/reference/': [
    {
      text: 'Configuration and CLI',
      items: [
        { text: 'Configuration', link: '/reference/configuration' },
        { text: 'Configuration examples', link: '/reference/examples' },
        { text: 'Expression language', link: '/reference/expressions' },
        { text: 'Bot names', link: '/reference/bot-names' },
        { text: 'CLI', link: '/reference/cli' },
      ],
    },
    {
      text: 'Runtime',
      items: [
        { text: 'gRPC API', link: '/reference/grpc-api' },
        { text: 'Admin endpoints', link: '/reference/admin-endpoints' },
        { text: 'Metrics', link: '/reference/metrics' },
        { text: 'Logs', link: '/reference/logs' },
        { text: 'Failure modes', link: '/reference/failure-modes' },
      ],
    },
    {
      text: 'Releases',
      items: [
        { text: 'Container image', link: '/reference/container-image' },
        { text: 'Versioning', link: '/reference/versioning' },
        { text: 'Changelog', link: '/reference/changelog' },
      ],
    },
  ],
}
