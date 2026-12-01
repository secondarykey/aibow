import React from 'react'
import ReactDOM from 'react-dom/client'
import App from './App'
// 画面の CSS。同じ強さのルールは後に書いたものが勝つので、この順(分ける前の style.css の上からの順)を変えない(0070)
import './styles/base.css'
import './styles/chat.css'
import './styles/list.css'
import './styles/settings.css'
import './styles/composer.css'
import './styles/profile.css'
import './styles/login-share.css'
import { initTheme } from './theme'
import { initBackend, session } from './backend'
import { LoginGate } from './components/Login'
import { UserChangedGate } from './components/UserChanged'
import { RestartGate } from './components/RestartGate'
import { UnsavedProvider } from './unsaved'

// 最初の描画の前に明るさを決める(Go から設定が届くまで OS の明るさで描くと、ちらつくため)
initTheme()

// Go を呼ぶ係の中身(デスクトップは Wails、ブラウザは fetch と SSE)を読み込んでから描く。
// デスクトップでは、ここで @wailsio/runtime が読み込まれ、ウィンドウのドラッグとリサイズ(Frameless)が効くようになる。
// ブラウザでは、描く前にログインが要るかを聞く(要るのにしていなければ、アプリの代わりにログインの画面を描く。0017 の 10-1)。
// 聞けなかったとき(aibow-server が止まっている)は、ログインが要らない形として描き、呼び出しのエラーで伝える
initBackend().then(async () => {
  await session().catch(() => undefined)
  ReactDOM.createRoot(document.getElementById('root') as HTMLElement).render(
    <React.StrictMode>
      <UserChangedGate>
        {/* モードを変えたら、ログインの画面もアプリの画面も覆う(0051 の決定事項 3。デスクトップのアプリだけ) */}
        <RestartGate>
          <LoginGate>
            {/* 保存していない変更の見張りと、離れる前の知らせ(0053) */}
            <UnsavedProvider>
              <App />
            </UnsavedProvider>
          </LoginGate>
        </RestartGate>
      </UserChangedGate>
    </React.StrictMode>,
  )
})
