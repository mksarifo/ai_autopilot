package runtime

import "autopilot/internal/logging"

func (r *Runtime) logDebug(msg string, fields ...logging.Field) {
	if r.logger != nil {
		r.logger.Debugw(msg, append([]logging.Field{logging.F("component", "runtime")}, fields...)...)
	}
}

func (r *Runtime) logInfo(msg string, fields ...logging.Field) {
	if r.logger != nil {
		r.logger.Infow(msg, append([]logging.Field{logging.F("component", "runtime")}, fields...)...)
	}
}

func (r *Runtime) logWarn(msg string, fields ...logging.Field) {
	if r.logger != nil {
		r.logger.Warnw(msg, append([]logging.Field{logging.F("component", "runtime")}, fields...)...)
	}
}

func (r *Runtime) logError(msg string, fields ...logging.Field) {
	if r.logger != nil {
		r.logger.Errorw(msg, append([]logging.Field{logging.F("component", "runtime")}, fields...)...)
	}
}
