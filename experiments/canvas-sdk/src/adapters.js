export async function mountQuickdraw(container, scene, saved, cameraChanged) {
  const [{ createQuickdraw, Store }] = await Promise.all([
    import('@quickdrawjs/core'),
    import('@quickdrawjs/core/quickdraw.css'),
  ])
  const store = new Store()
  store.loadSnapshot(saved ?? {
    document: {
      store: Object.fromEntries(scene.map(({ id, x, y, width, height }, index) => [id, {
        id, x, y, typeName: 'shape', type: 'geo', rot: 0, z: index,
        props: { geo: 'rectangle', w: width, h: height, size: 's', dash: 'solid', fill: 'none', color: 'blue' },
      }])),
    },
  })
  const { editor } = createQuickdraw({ container, store, grid: 'none', watermark: false })
  editor.on('camera', () => cameraChanged(editor.camera))
  cameraChanged(editor.camera)
  return {
    move: (camera) => editor.setCamera(camera),
    save: () => store.getSnapshot(),
    count: () => store.shapes().length,
    pen: () => editor.setTool('draw'),
  }
}

export async function mountExcalidraw(container, scene, saved, cameraChanged) {
  const [{ createElement }, { createRoot }, { Excalidraw, convertToExcalidrawElements }] = await Promise.all([
    import('react'),
    import('react-dom/client'),
    import('@excalidraw/excalidraw'),
    import('@excalidraw/excalidraw/index.css'),
  ])
  const elements = saved ?? convertToExcalidrawElements(scene.map(({ id, x, y, width, height }) => ({
    id, x, y, width, height, type: 'rectangle', strokeWidth: 1, roughness: 0, strokeColor: '#2f6fed',
  })), { regenerateIds: false })
  const api = await new Promise((resolve) => {
    createRoot(container).render(createElement(Excalidraw, {
      initialData: { elements, scrollToContent: false, appState: { viewBackgroundColor: '#fbf9f4' } },
      excalidrawAPI: resolve,
      onChange: (_elements, state) => cameraChanged({ x: state.scrollX, y: state.scrollY, z: state.zoom.value }),
      UIOptions: { canvasActions: { loadScene: false, saveToActiveFile: false } },
    }))
  })
  return {
    move: ({ x, y, z }) => api.updateScene({ appState: { scrollX: x, scrollY: y, zoom: { value: z } } }),
    save: () => api.getSceneElements(),
    count: () => api.getSceneElements().length,
    pen: () => api.setActiveTool({ type: 'freedraw' }),
  }
}
