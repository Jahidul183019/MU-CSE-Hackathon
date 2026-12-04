import { Component, type ReactNode } from 'react'
import { ErrorState } from '@/components/ops/panel'

/**
 * Keeps the shell, navigation and other incidents usable when one view fails to render.
 * The layout mounts it with key={pathname}, so moving to another screen starts clean.
 */
export class ErrorBoundary extends Component<{ children: ReactNode }, { error: Error | null }> {
  state = { error: null as Error | null }

  static getDerivedStateFromError(error: Error) {
    return { error }
  }

  render() {
    if (this.state.error)
      return <ErrorState title="This view could not be displayed" detail={`${this.state.error.message}. Other screens and the stored history are unaffected.`} />
    return this.props.children
  }
}
