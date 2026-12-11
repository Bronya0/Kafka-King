/*
 * Copyright 2025 Bronya0 <tangssst@163.com>.
 * Author Github: https://github.com/Bronya0
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     https://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package backend

import (
	"app/backend/common"
	"context"
	"fmt"
	"log"
	"runtime"
	"runtime/debug"
	"sync"
	"time"

	"github.com/go-resty/resty/v2"
)

const startupPingTimeout = 5 * time.Second

// App struct
type App struct {
	pingContextOnce sync.Once
	pingCtx         context.Context
	cancelPings     context.CancelFunc
}

// NewApp creates a new App application struct
func NewApp() *App {
	return &App{}
}

// Start is called at application startup
func (a *App) Start(ctx context.Context) {
	a.initPingContext(ctx)
	log.Println("===注意，接下来前端执行onMounted，后端初始化必须在此处完成===")
}

// DomReady is called after front-end resources have been loaded
func (a *App) DomReady(ctx context.Context) {
	log.Println("===最后一步，页面即将显示……可以执行后端异步任务===")

	// 统计版本使用情况
	go func() {
		defer func() {
			if err := recover(); err != nil {
				fmt.Println(string(debug.Stack()))
			}
		}()
		_ = a.sendStartupPing(ctx, common.PingUrl, startupPingTimeout)
	}()
}

func (a *App) initPingContext(ctx context.Context) {
	// Wails v2 shares a runtime context across callbacks but does not cancel
	// it at shutdown. Initialize our child once even if the callbacks race.
	a.pingContextOnce.Do(func() {
		a.pingCtx, a.cancelPings = context.WithCancel(ctx)
	})
}

func (a *App) sendStartupPing(ctx context.Context, url string, timeout time.Duration) error {
	a.initPingContext(ctx)
	if err := a.pingCtx.Err(); err != nil {
		return err
	}
	client := resty.New().SetTimeout(timeout)
	defer client.GetClient().CloseIdleConnections()
	body := map[string]any{
		"name":     common.AppName,
		"version":  common.Version,
		"platform": runtime.GOOS,
	}
	_, err := client.R().SetContext(a.pingCtx).SetBody(body).Post(url)
	return err
}

// BeforeClose is called when the application is about to quit,
// either by clicking the window close button or calling runtime.Quit.
// Returning true will cause the application to continue, false will continue shutdown as normal.
func (a *App) BeforeClose(ctx context.Context) (prevent bool) {
	return false
}

// Shutdown is called at application termination
func (a *App) Shutdown(ctx context.Context) {
	a.initPingContext(ctx)
	a.cancelPings()
}
